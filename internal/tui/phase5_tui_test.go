package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/devca"
	"github.com/Codfish789/NetworkHelper-TUI/internal/gitca"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

type fakeTUIEnvStore struct {
	mu   sync.Mutex
	vals map[string]string
}

func (f *fakeTUIEnvStore) Read(names []string) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]string, len(names))
	for _, k := range names {
		if v, ok := f.vals[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (f *fakeTUIEnvStore) Apply(vars map[string]string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.vals == nil {
		f.vals = map[string]string{}
	}
	for k, v := range vars {
		f.vals[k] = v
	}
	return []string{"fake-tui-env"}, nil
}

func (f *fakeTUIEnvStore) Remove(names []string, expectedPath string, samePath func(a, b string) bool) ([]string, []string, []string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var removed, preserved []string
	for _, k := range names {
		cur, ok := f.vals[k]
		if !ok {
			continue
		}
		if samePath != nil && !samePath(cur, expectedPath) {
			preserved = append(preserved, k)
			continue
		}
		delete(f.vals, k)
		removed = append(removed, k)
	}
	return removed, preserved, []string{"fake-tui-env"}, nil
}

func TestPhase5TUIOutboundInterfaceDevToolsCAAndWebUIBasePath(t *testing.T) {
	origDevCA := tuiDevCAManager
	defer func() { tuiDevCAManager = origDevCA }()

	tmpCfg := t.TempDir()
	fakeEnv := &fakeTUIEnvStore{vals: map[string]string{}}
	var gitMu sync.Mutex
	gitCfg := map[string]string{}
	fakeGit := &gitca.Manager{
		GOOS:          "linux",
		UserConfigDir: func() (string, error) { return tmpCfg, nil },
		RunGit: func(ctx context.Context, args ...string) (string, string, int, error) {
			gitMu.Lock()
			defer gitMu.Unlock()
			if len(args) == 1 && args[0] == "--version" {
				return "git version 2.45.0\n", "", 0, nil
			}
			if len(args) >= 3 && args[0] == "config" && args[1] == "--global" {
				if args[2] == "--get-all" && len(args) == 6 {
					v, ok := gitCfg[args[5]]
					if !ok {
						return "", "", 1, &fakeGitExitError{code: 1}
					}
					return v + "\x00", "", 0, nil
				}
				if args[2] == "--unset" && len(args) == 4 {
					delete(gitCfg, args[3])
					return "", "", 0, nil
				}
				if len(args) == 4 {
					gitCfg[args[2]] = args[3]
					return "", "", 0, nil
				}
			}
			return "", "", 0, nil
		},
	}
	tuiDevCAManager = &devca.Manager{
		GOOS:          "linux",
		UserConfigDir: func() (string, error) { return tmpCfg, nil },
		EnvStore:      fakeEnv,
		GitManager:    fakeGit,
	}

	var mu sync.Mutex
	outboundIface := ""
	var patchedIfaces []string
	var bundleDownloads int
	sampleBundle := "-----BEGIN CERTIFICATE-----\nPHASE5TUICABUNDLE\n-----END CERTIFICATE-----\n"

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 25,
				Info:          client.CoreInfo{Version: "1.9.0", OS: "linux", Arch: "amd64", Mode: "user"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "ip", Writable: true},
				Proxy:         client.ProxyStatus{Running: true, Listen: "127.0.0.1:443", SNIMode: "auto"},
				CA:            client.CAStatus{Exists: true, SystemTrusted: true, CertPath: "/tmp/ca.crt"},
				Config: map[string]any{
					"outboundInterface": outboundIface,
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/network/interfaces":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.NetworkInterfacesResponse{
				Configured: outboundIface,
				Interfaces: []client.NetworkInterfaceInfo{
					{Name: "eth0", Index: 2, IPv4: []string{"192.168.1.20"}, Up: true},
					{Name: "Wi-Fi", Index: 3, IPv4: []string{"192.168.1.30"}, Up: true},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			w.Header().Set("Content-Type", "application/json")
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if v, ok := body["outboundInterface"].(string); ok {
				outboundIface = v
				patchedIfaces = append(patchedIfaces, v)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 26})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ca/bundle":
			bundleDownloads++
			w.Header().Set("Content-Type", "application/x-pem-file")
			_, _ = w.Write([]byte(sampleBundle))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	webCfgPath := filepath.Join(t.TempDir(), "webui.json")
	// Scripted session:
	// 1) o -> 2 (select Wi-Fi) -> 0 (clear to OS default) -> b
	// 2) 9 -> v (Dev Tools CA) -> 2 -> node,cargo (apply) -> 3 (remove all) -> b
	// 3) w -> 2 (configure WebUI) -> "" (listen), "/nh" (basePath), "" (allowLAN), "" (auth), "" (token), "" (cert), "" (key)
	// 4) q
	script := strings.Join([]string{
		"o", "2", "0", "b",
		"9", "v", "2", "node,cargo", "3", "b",
		"w", "2", "", "/nh", "", "", "", "", "",
		"q",
	}, "\n") + "\n"

	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	defer cli.Close()
	var out bytes.Buffer
	app := New(Options{
		In:              strings.NewReader(script),
		Out:             &out,
		Client:          cli,
		Lang:            i18n.EN,
		WebUIListen:     "127.0.0.1:0",
		WebUIConfigPath: webCfgPath,
	})
	if err := app.Run(context.Background()); err != nil {
		t.Fatalf("Phase-5 TUI session failed: %v", err)
	}

	mu.Lock()
	gotPatches := append([]string(nil), patchedIfaces...)
	gotBundleDownloads := bundleDownloads
	mu.Unlock()

	if len(gotPatches) != 2 || gotPatches[0] != "Wi-Fi" || gotPatches[1] != "" {
		t.Fatalf("expected outboundInterface patches [Wi-Fi, \"\"], got %#v", gotPatches)
	}
	if gotBundleDownloads != 1 {
		t.Fatalf("expected 1 CA bundle download for Dev Tools CA, got %d", gotBundleDownloads)
	}
	if len(fakeEnv.vals) != 0 {
		t.Fatalf("expected all managed devca env vars removed after option 3, got %#v", fakeEnv.vals)
	}
	if gotBP := app.web.Config().BasePath; gotBP != "/nh" {
		t.Fatalf("expected WebUI BasePath=/nh, got %q", gotBP)
	}
	persisted, perr := webui.LoadConfig(webCfgPath)
	if perr != nil || persisted.BasePath != "/nh" {
		t.Fatalf("expected persisted WebUI BasePath=/nh, err=%v cfg=%#v", perr, persisted)
	}

	rendered := out.String()
	for _, want := range []string{
		"Outbound interface set to Wi-Fi.",
		"Outbound interface cleared",
		"Dev-tool CA trust applied:",
		"Dev-tool CA trust removed:",
		"WebUI configuration saved.",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("expected TUI output to contain %q:\n%s", want, rendered)
		}
	}
}
