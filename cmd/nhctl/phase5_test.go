package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/devca"
	"github.com/Codfish789/NetworkHelper-TUI/internal/gitca"
)

type fakeCLIEnvStore struct {
	mu   sync.Mutex
	vals map[string]string
}

func (f *fakeCLIEnvStore) Read(names []string) (map[string]string, error) {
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

func (f *fakeCLIEnvStore) Apply(vars map[string]string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.vals == nil {
		f.vals = map[string]string{}
	}
	for k, v := range vars {
		f.vals[k] = v
	}
	return []string{"fake-env"}, nil
}

func (f *fakeCLIEnvStore) Remove(names []string, expectedPath string, samePath func(a, b string) bool) ([]string, []string, []string, error) {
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
	return removed, preserved, []string{"fake-env"}, nil
}

func TestPhase5CLINetInterfacesConfigOutboundAndFlexibleRulePatterns(t *testing.T) {
	var mu sync.Mutex
	configuredIface := "eth0"
	var patches []map[string]any
	var lastUpsert client.Rule
	var lastPatch map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/network/interfaces":
			_ = json.NewEncoder(w).Encode(client.NetworkInterfacesResponse{
				Configured: configuredIface,
				Interfaces: []client.NetworkInterfaceInfo{
					{Name: "eth0", Index: 2, IPv4: []string{"192.168.1.10"}, IPv6: []string{"fe80::1"}, Up: true, Virtual: false},
					{Name: "tun0", Index: 5, IPv4: []string{"10.8.0.2"}, Up: true, Virtual: true},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 21,
				Info:          client.CoreInfo{Version: "1.9.0", OS: "linux", Arch: "amd64", Mode: "user"},
				Modes:         client.ModeStatus{HostsOptimize: true, SNIGuard: true, EffectiveMode: "combined"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "loopback", Writable: true, EntryCount: 2},
				Proxy:         client.ProxyStatus{Running: true, Listen: "127.0.0.1:443", SNIMode: "auto"},
				Config: map[string]any{
					"outboundInterface": configuredIface,
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			patches = append(patches, body)
			if v, ok := body["outboundInterface"].(string); ok {
				configuredIface = v
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 22})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/rules":
			lastUpsert = client.Rule{}
			_ = json.NewDecoder(r.Body).Decode(&lastUpsert)
			_ = json.NewEncoder(w).Encode(client.RulesResponse{Version: 5, Rules: []client.Rule{lastUpsert}})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/rules/"):
			lastPatch = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&lastPatch)
			_ = json.NewEncoder(w).Encode(client.RulesResponse{Version: 6})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	base := []string{"--core-url", srv.URL, "--data-dir", t.TempDir()}

	// 1. nhctl net interfaces (table + --json)
	var code int
	tableOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "net", "interfaces"))
	})
	if code != 0 || !strings.Contains(tableOut, "eth0 *") || !strings.Contains(tableOut, "tun0") || !strings.Contains(tableOut, "virtual") {
		t.Fatalf("net interfaces table mismatch (code=%d):\n%s", code, tableOut)
	}
	jsonOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "net", "interfaces", "--json"))
	})
	var parsedNet client.NetworkInterfacesResponse
	if code != 0 || json.Unmarshal([]byte(jsonOut), &parsedNet) != nil || parsedNet.Configured != "eth0" || len(parsedNet.Interfaces) != 2 {
		t.Fatalf("net interfaces --json mismatch (code=%d): %s", code, jsonOut)
	}

	// 2. nhctl config set outboundInterface <name|off> + invalid exit 2
	_ = captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "config", "set", "outboundInterface", "Wi-Fi"))
	})
	if code != 0 {
		t.Fatalf("config set outboundInterface Wi-Fi failed: %d", code)
	}
	_ = captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "config", "set", "outboundInterface", "off"))
	})
	if code != 0 {
		t.Fatalf("config set outboundInterface off failed: %d", code)
	}
	if badCode := run(append(append([]string{}, base...), "config", "set", "outboundInterface", "eth0/bad")); badCode != 2 {
		t.Fatalf("expected exit 2 for invalid outboundInterface, got %d", badCode)
	}
	mu.Lock()
	if len(patches) != 2 || patches[0]["outboundInterface"] != "Wi-Fi" || patches[1]["outboundInterface"] != "" {
		mu.Unlock()
		t.Fatalf("unexpected outboundInterface patches: %#v", patches)
	}
	mu.Unlock()

	// 3. rules add & patch accept mid-wildcard glob and controlled re:... regex, reject catch-all & double-star
	_ = captureStdout(t, func() {
		code = run(append(append([]string{}, base...),
			"rules", "add",
			"--id", "flex-rule",
			"--domains", `cdn-*.example.com,re:^api-[0-9]+\.example\.com$`,
			"--exclude", `re:^admin\.example\.com$`,
		))
	})
	if code != 0 || len(lastUpsert.Domains) != 2 || lastUpsert.Domains[0] != "cdn-*.example.com" || len(lastUpsert.ExcludeDomains) != 1 {
		t.Fatalf("rules add flexible patterns failed: code=%d upsert=%#v", code, lastUpsert)
	}

	_ = captureStdout(t, func() {
		code = run(append(append([]string{}, base...),
			"rules", "patch", "flex-rule",
			"--domains", `img-*-eu.example.com`,
			"--exclude", `*.internal.example.com`,
		))
	})
	if code != 0 || lastPatch["domains"] == nil || lastPatch["excludeDomains"] == nil {
		t.Fatalf("rules patch flexible patterns failed: code=%d patch=%#v", code, lastPatch)
	}

	const pattern = `re:(?i)^cdn-[0-9]{1,3}\.example\.com$`
	_ = captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "rules", "patch", "flex-rule", "--domains", pattern+",*.img-*.example.com", "--exclude", pattern, "--expected-version", "42", "--tls-check", "inherit"))
	})
	if code != 0 || lastPatch["expectedVersion"] != float64(42) || lastPatch["clearTlsCheck"] != true || lastPatch["tlsCheck"] != nil {
		t.Fatalf("expected guarded TLS inheritance patch: %#v", lastPatch)
	}
	ds := lastPatch["domains"].([]any)
	ex := lastPatch["excludeDomains"].([]any)
	if len(ds) != 2 || ds[0] != pattern || len(ex) != 1 || ex[0] != pattern {
		t.Fatalf("RE2 changed: %#v", lastPatch)
	}
	if badCode := run(append(append([]string{}, base...), "rules", "add", "--id", "bad1", "--domains", "re:.*")); badCode != 2 {
		t.Fatalf("expected exit 2 for catch-all regex, got %d", badCode)
	}
	if badCode := run(append(append([]string{}, base...), "rules", "patch", "flex-rule", "--domains", "a**b.example.com")); badCode != 2 {
		t.Fatalf("expected exit 2 for double-star glob, got %d", badCode)
	}
}

func TestPhase5CLICADevToolsWebUIBasePathAndCompletions(t *testing.T) {
	mockBundle := "-----BEGIN CERTIFICATE-----\nPHASE5DEVTOOLS\n-----END CERTIFICATE-----\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/ca/bundle" {
			w.Header().Set("Content-Type", "application/x-pem-file")
			_, _ = w.Write([]byte(mockBundle))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	// Isolate devca manager cleanly with fake EnvStore + fake GitCA
	tmp := t.TempDir()
	fakeStore := &fakeCLIEnvStore{vals: map[string]string{}}
	fakeGitCfg := map[string]string{}
	fakeGit := &gitca.Manager{
		GOOS:          "linux",
		UserConfigDir: func() (string, error) { return tmp, nil },
		RunGit: func(_ context.Context, args ...string) (string, string, int, error) {
			if len(args) > 0 && args[0] == "--version" {
				return "git version 2.45.0", "", 0, nil
			}
			if len(args) >= 3 && args[0] == "config" && args[1] == "--global" {
				switch args[2] {
				case "--get-all":
					if v, ok := fakeGitCfg[args[5]]; ok {
						return v + "\x00", "", 0, nil
					}
					return "", "", 1, os.ErrNotExist
				case "--unset":
					delete(fakeGitCfg, args[3])
					return "", "", 0, nil
				default:
					if len(args) >= 4 {
						fakeGitCfg[args[2]] = args[3]
					}
					return "", "", 0, nil
				}
			}
			return "", "", 0, nil
		},
	}
	origDevMgr := cliDevCAManager
	cliDevCAManager = &devca.Manager{
		GOOS:          "linux",
		UserConfigDir: func() (string, error) { return tmp, nil },
		EnvStore:      fakeStore,
		GitManager:    fakeGit,
	}
	defer func() { cliDevCAManager = origDevMgr }()

	dataDir := t.TempDir()
	base := []string{"--core-url", srv.URL, "--data-dir", dataDir}

	// 1. ca devtools apply node python cargo + status --json + remove all
	var code int
	applyJSON := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "devtools", "apply", "node", "python", "cargo", "--json"))
	})
	var applyRes devca.ApplyReport
	if code != 0 || json.Unmarshal([]byte(applyJSON), &applyRes) != nil || !applyRes.Applied || len(applyRes.Tools) != 3 {
		t.Fatalf("ca devtools apply failed (code=%d): %s", code, applyJSON)
	}
	expectedBundle := filepath.Join(tmp, "networkhelper", "ca-bundle.pem")
	if fakeStore.vals["NODE_EXTRA_CA_CERTS"] != expectedBundle ||
		fakeStore.vals["REQUESTS_CA_BUNDLE"] != expectedBundle ||
		fakeStore.vals["SSL_CERT_FILE"] != expectedBundle ||
		fakeStore.vals["CARGO_HTTP_CAINFO"] != expectedBundle {
		t.Fatalf("unexpected devca env vars after apply: %#v", fakeStore.vals)
	}

	statusOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "devtools", "status"))
	})
	if code != 0 || !strings.Contains(statusOut, "node") || !strings.Contains(statusOut, "python") || !strings.Contains(statusOut, "cargo") {
		t.Fatalf("ca devtools status mismatch (code=%d):\n%s", code, statusOut)
	}

	removeOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "devtools", "remove", "all"))
	})
	if code != 0 || !strings.Contains(removeOut, "removed=true") || len(fakeStore.vals) != 0 {
		t.Fatalf("ca devtools remove failed (code=%d, vals=%#v): %s", code, fakeStore.vals, removeOut)
	}

	if badCode := run(append(append([]string{}, base...), "ca", "devtools", "status", "unknownTool")); badCode != 2 {
		t.Fatalf("expected exit 2 for unknown devtool, got %d", badCode)
	}

	// 2. webui config set basePath <path|off> (positional + flag) & --webui-base-path
	setPosOut := captureStdout(t, func() {
		code = run([]string{"--data-dir", dataDir, "webui", "config", "set", "basePath", "/nh/ui", "--json"})
	})
	var webCfgMap map[string]any
	if code != 0 || json.Unmarshal([]byte(setPosOut), &webCfgMap) != nil || webCfgMap["basePath"] != "/nh/ui" {
		t.Fatalf("webui config set basePath positional failed (code=%d): %s", code, setPosOut)
	}

	setFlagOut := captureStdout(t, func() {
		code = run([]string{"--data-dir", dataDir, "webui", "config", "set", "--base-path", "/ops/", "--json"})
	})
	if code != 0 || json.Unmarshal([]byte(setFlagOut), &webCfgMap) != nil || webCfgMap["basePath"] != "/ops" {
		t.Fatalf("webui config set --base-path failed (code=%d): %s", code, setFlagOut)
	}

	clearOut := captureStdout(t, func() {
		code = run([]string{"--data-dir", dataDir, "webui", "config", "set", "basePath", "off", "--json"})
	})
	if code != 0 || json.Unmarshal([]byte(clearOut), &webCfgMap) != nil || webCfgMap["basePath"] != "" {
		t.Fatalf("webui config set basePath off failed (code=%d): %s", code, clearOut)
	}

	if badCode := run([]string{"--data-dir", dataDir, "webui", "config", "set", "basePath", "/../evil"}); badCode != 2 {
		t.Fatalf("expected exit 2 for traversal basePath, got %d", badCode)
	}

	parsed, perr := parseCLIArgs([]string{"--webui-base-path", "/proxy/nh", "webui"})
	if perr != nil || !parsed.seen["webui-base-path"] || parsed.g.webuiBasePath != "/proxy/nh" {
		t.Fatalf("parseCLIArgs --webui-base-path failed: err=%v parsed=%#v", perr, parsed)
	}

	// 3. All 4 shell completions include Phase-5 additions
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		script, ok := renderCompletionScript(shell)
		if !ok {
			t.Fatalf("missing completion script for %s", shell)
		}
		for _, want := range []string{"net", "interfaces", "outboundInterface", "devtools", "webui-base-path"} {
			if !strings.Contains(script, want) {
				t.Fatalf("%s completion missing %q", shell, want)
			}
		}
	}
}
