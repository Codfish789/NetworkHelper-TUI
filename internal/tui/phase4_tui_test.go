package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/gitca"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
)

func TestPhase4TUIECHSystemDNSPrivateForwardFirefoxAndGitCA(t *testing.T) {
	origGitCA := tuiGitCAManager
	defer func() { tuiGitCAManager = origGitCA }()

	tmpCfg := t.TempDir()
	var gitMu sync.Mutex
	gitCfg := map[string]string{}
	tuiGitCAManager = &gitca.Manager{
		GOOS: "linux",
		UserConfigDir: func() (string, error) {
			return tmpCfg, nil
		},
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

	var mu sync.Mutex
	sniMode := "auto"
	dnsListen := "127.0.0.1:5353"
	autoSysDNS := false
	sysDNSActive := false
	sysDNSIfaces := []string{}
	allowPrivate := true
	privateDomains := []string{"local", "lan"}
	ffInstalled := false
	ffPath := "/etc/firefox/policies/policies.json"
	bundlePath := "/var/lib/networkhelper/ca-bundle.pem"
	var applySysCalls, restoreSysCalls, ffApplyCalls, ffRemoveCalls, bundleDownloads int

	sampleBundle := "-----BEGIN CERTIFICATE-----\nMIIBFAKECERTDATA==\n-----END CERTIFICATE-----\n"

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 10,
				Info:          client.CoreInfo{Version: "1.8.0", OS: "linux", Arch: "amd64", Mode: "user"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "ip", Writable: true},
				Proxy:         client.ProxyStatus{Running: true, Listen: "127.0.0.1:443", SNIMode: sniMode},
				CA: client.CAStatus{
					Exists:                 true,
					SystemTrusted:          true,
					CertPath:               "/var/lib/networkhelper/ca.crt",
					BundlePath:             bundlePath,
					FirefoxPolicyInstalled: ffInstalled,
					FirefoxPolicyPath:      ffPath,
				},
				DNSServer: client.DNSServerStatus{
					Running:                true,
					Enabled:                true,
					Listen:                 dnsListen,
					Queries:                100,
					RuleHits:               25,
					HTTPSSuppressed:        8,
					AutoConfigureSystemDNS: autoSysDNS,
					AllowPrivateForward:    allowPrivate,
					PrivateDomains:         append([]string(nil), privateDomains...),
					SystemDNSActive:        sysDNSActive,
					SystemDNSInterfaces:    append([]string(nil), sysDNSIfaces...),
					PrivateForwarded:       17,
				},
				Config: map[string]any{
					"proxySniMode": sniMode,
					"dnsServer": map[string]any{
						"enabled":                true,
						"listen":                 dnsListen,
						"autoConfigureSystemDns": autoSysDNS,
						"allowPrivateForward":    allowPrivate,
						"privateDomains":         append([]string(nil), privateDomains...),
					},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			w.Header().Set("Content-Type", "application/json")
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if m, ok := body["proxySniMode"].(string); ok {
				sniMode = m
			}
			if ds, ok := body["dnsServer"].(map[string]any); ok {
				if l, ok := ds["listen"].(string); ok {
					dnsListen = l
				}
				if a, ok := ds["autoConfigureSystemDns"].(bool); ok {
					autoSysDNS = a
				}
				if p, ok := ds["allowPrivateForward"].(bool); ok {
					allowPrivate = p
				}
				if arr, ok := ds["privateDomains"].([]any); ok {
					next := make([]string, 0, len(arr))
					for _, it := range arr {
						if s, ok := it.(string); ok {
							next = append(next, s)
						}
					}
					privateDomains = next
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 11})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/dns/system/apply":
			w.Header().Set("Content-Type", "application/json")
			applySysCalls++
			sysDNSActive = true
			sysDNSIfaces = []string{"eth0"}
			_ = json.NewEncoder(w).Encode(client.SystemDNSResult{
				Applied:    true,
				Active:     true,
				Interfaces: []string{"eth0"},
				Message:    "applied",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/dns/system/restore":
			w.Header().Set("Content-Type", "application/json")
			restoreSysCalls++
			sysDNSActive = false
			sysDNSIfaces = nil
			_ = json.NewEncoder(w).Encode(client.SystemDNSResult{
				Restored: true,
				Active:   false,
				Message:  "restored",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ca/firefox-policy/apply":
			w.Header().Set("Content-Type", "application/json")
			ffApplyCalls++
			ffInstalled = true
			_ = json.NewEncoder(w).Encode(client.FirefoxPolicyApplyResponse{
				Applied:         true,
				Installed:       true,
				Path:            ffPath,
				CertPath:        "/var/lib/networkhelper/ca.crt",
				RestartRequired: true,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ca/firefox-policy/remove":
			w.Header().Set("Content-Type", "application/json")
			ffRemoveCalls++
			ffInstalled = false
			_ = json.NewEncoder(w).Encode(client.FirefoxPolicyApplyResponse{
				Removed:   true,
				Installed: false,
				Path:      ffPath,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ca/bundle":
			bundleDownloads++
			w.Header().Set("Content-Type", "application/x-pem-file")
			_, _ = w.Write([]byte(sampleBundle))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	// Scripted session covering all Phase-4 TUI menus:
	// 1) Proxy -> s -> ech (returns to main menu)
	// 2) Proxy -> f (apply Firefox policy)
	// 3) Proxy -> x (remove Firefox policy)
	// 4) Proxy -> g (Git CA Trust) -> 1 (apply bundle on linux) -> 3 (remove) -> b
	// 5) Local DNS (n):
	//    - 3 (toggle auto-configure rejected because listen is :5353)
	//    - 2 -> 127.0.0.1:53 (change to loopback :53)
	//    - 3 (toggle auto-configure ON)
	//    - 4 (apply system DNS)
	//    - 5 (restore system DNS)
	//    - 6 (toggle private forward OFF)
	//    - 7 -> *.lan (rejected wildcard)
	//    - 7 -> corp,intranet,home.arpa (accepted)
	//    - b
	// 6) q (quit)
	script := strings.Join([]string{
		"9", "s", "ech",
		"9", "f",
		"9", "x",
		"9", "g", "1", "3", "b",
		"n", "3", "2", "127.0.0.1:53", "3", "4", "5", "6", "7", "*.lan", "7", "corp,intranet,home.arpa", "b",
		"q",
	}, "\n") + "\n"

	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	defer cli.Close()
	var out bytes.Buffer
	app := New(Options{
		In:          strings.NewReader(script),
		Out:         &out,
		Client:      cli,
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app.Run(context.Background()); err != nil {
		t.Fatalf("Phase-4 TUI session failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if sniMode != "ech" {
		t.Fatalf("expected proxySniMode=ech, got %q", sniMode)
	}
	if ffApplyCalls != 1 || ffRemoveCalls != 1 {
		t.Fatalf("expected firefox apply=1 remove=1, got apply=%d remove=%d", ffApplyCalls, ffRemoveCalls)
	}
	if bundleDownloads != 1 {
		t.Fatalf("expected 1 CA bundle download for Git CA trust, got %d", bundleDownloads)
	}
	if dnsListen != "127.0.0.1:53" || !autoSysDNS {
		t.Fatalf("expected dnsListen=127.0.0.1:53 autoSysDNS=true, got listen=%q auto=%v", dnsListen, autoSysDNS)
	}
	if applySysCalls != 1 || restoreSysCalls != 1 {
		t.Fatalf("expected applySysCalls=1 restoreSysCalls=1, got apply=%d restore=%d", applySysCalls, restoreSysCalls)
	}
	if allowPrivate {
		t.Fatalf("expected allowPrivateForward toggled to false")
	}
	if strings.Join(privateDomains, ",") != "corp,intranet,home.arpa" {
		t.Fatalf("expected privateDomains=[corp intranet home.arpa], got %v", privateDomains)
	}

	rendered := out.String()
	for _, want := range []string{
		"Proxy SNI mode updated to ech.",
		"Firefox Policy: installed=",
		"Combined Bundle: /var/lib/networkhelper/ca-bundle.pem",
		"Firefox Enterprise Policy applied",
		"Firefox Enterprise Policy removed",
		"Git CA trust applied",
		"Git CA trust removal",
		"requires loopback port 53",
		"System DNS applied (eth0)",
		"System DNS restored",
		"Private/LAN DNS domains updated (3 entries)",
		"Forwarded: 17",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("expected TUI output to contain %q:\n%s", want, rendered)
		}
	}
}

type fakeGitExitError struct{ code int }

func (e *fakeGitExitError) Error() string { return "exit status 1" }
