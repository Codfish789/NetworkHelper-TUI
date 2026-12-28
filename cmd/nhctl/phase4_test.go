package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/gitca"
)

func TestPhase4CLIECHSystemDNSConfigSetAndDiagnostics(t *testing.T) {
	var mu sync.Mutex
	var patches []map[string]any
	var lastRulePatch map[string]any
	var lastRuleID string
	var sysDNSApplied, sysDNSRestored bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 15,
				Info:          client.CoreInfo{Version: "1.8.0", OS: "linux", Arch: "amd64", Mode: "user"},
				Modes:         client.ModeStatus{HostsOptimize: true, SNIGuard: true, EffectiveMode: "combined"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "loopback", Writable: true, EntryCount: 2},
				Proxy:         client.ProxyStatus{Running: true, Listen: "127.0.0.1:443", SNIMode: "ech"},
				DNSServer: client.DNSServerStatus{
					Running:                true,
					Enabled:                true,
					Listen:                 "127.0.0.1:53",
					AutoConfigureSystemDNS: true,
					AllowPrivateForward:    true,
					PrivateDomains:         []string{"local", "lan", "corp"},
					SystemDNSActive:        sysDNSApplied && !sysDNSRestored,
					SystemDNSInterfaces:    []string{"Wi-Fi"},
					Queries:                99,
					RuleHits:               20,
					HTTPSSuppressed:        5,
					PrivateForwarded:       11,
				},
				Config: map[string]any{
					"proxy": map[string]any{"sniMode": "ech"},
					"dnsServer": map[string]any{
						"enabled":                true,
						"listen":                 "127.0.0.1:53",
						"autoConfigureSystemDns": true,
						"allowPrivateForward":    true,
						"privateDomains":         []string{"local", "lan", "corp"},
					},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			patches = append(patches, body)
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 16})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/rules/"):
			lastRuleID = strings.TrimPrefix(r.URL.Path, "/api/v1/rules/")
			lastRulePatch = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&lastRulePatch)
			_ = json.NewEncoder(w).Encode(client.RulesResponse{Version: 4})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/diagnostics/domain":
			_ = json.NewEncoder(w).Encode(client.DomainDiagnoseReport{
				Domain:            "cloudflare.com",
				EffectiveMode:     "combined",
				EffectiveSNIMode:  "auto",
				ResolvedIPs:       []string{"104.16.132.229"},
				SelectedIP:        "104.16.132.229",
				TCPLatencyMs:      18.2,
				ECHSupported:      true,
				Verdict:           "sni_blocked",
				RecommendedAction: "use_ech",
				Summary:           "Direct SNI reset; TLS ECH succeeded.",
				DurationMs:        240,
				Strategies: []client.DomainStrategyCheck{
					{Strategy: "real", OK: false, ErrorKind: "reset", Error: "connection reset"},
					{Strategy: "ech", OK: true, LatencyMs: 24.5},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/dns/system/apply":
			sysDNSApplied = true
			sysDNSRestored = false
			_ = json.NewEncoder(w).Encode(client.SystemDNSResult{
				Applied:         true,
				Active:          true,
				Interfaces:      []string{"Wi-Fi"},
				OriginalServers: []string{"192.168.1.1"},
				BackupPath:      "/var/lib/nh/sysdns_backup.json",
				Message:         "System DNS switched to 127.0.0.1",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/dns/system/restore":
			sysDNSRestored = true
			_ = json.NewEncoder(w).Encode(client.SystemDNSResult{
				Restored:   true,
				Active:     false,
				Interfaces: []string{"Wi-Fi"},
				Message:    "System DNS restored",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	base := []string{"--core-url", srv.URL, "--data-dir", t.TempDir()}

	// 1. ECH accepted in proxy sni-mode, mode --sni-mode, rules patch --sni-mode
	var code int
	_ = captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "proxy", "sni-mode", "ech"))
	})
	if code != 0 {
		t.Fatalf("proxy sni-mode ech failed: %d", code)
	}
	_ = captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "mode", "--sni-mode", "ech"))
	})
	if code != 0 {
		t.Fatalf("mode --sni-mode ech failed: %d", code)
	}
	_ = captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "rules", "patch", "cloudflare-rule", "--sni-mode", "ech"))
	})
	if code != 0 || lastRuleID != "cloudflare-rule" || lastRulePatch["sniMode"] != "ech" {
		t.Fatalf("rules patch --sni-mode ech failed: code=%d id=%q patch=%#v", code, lastRuleID, lastRulePatch)
	}

	// 2. nhctl diagnose displays ech strategy & use_ech recommendation cleanly
	diagOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "diagnose", "cloudflare.com"))
	})
	if code != 0 || !strings.Contains(diagOut, "ECH        : supported") || !strings.Contains(diagOut, "ech") || !strings.Contains(diagOut, "use_ech") {
		t.Fatalf("diagnose ECH output mismatch (code=%d):\n%s", code, diagOut)
	}

	// 3. nhctl dns system apply | status | restore (human + --json)
	applyOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "dns", "system", "apply"))
	})
	if code != 0 || !sysDNSApplied || !strings.Contains(applyOut, "applied=true") || !strings.Contains(applyOut, "Wi-Fi") {
		t.Fatalf("dns system apply failed (code=%d): %s", code, applyOut)
	}
	statusOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "dns", "system", "status"))
	})
	if code != 0 || !strings.Contains(statusOut, "active=true") || !strings.Contains(statusOut, "forwarded=11") || !strings.Contains(statusOut, "corp") {
		t.Fatalf("dns system status failed (code=%d):\n%s", code, statusOut)
	}
	statusJSON := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "dns", "system", "status", "--json"))
	})
	var parsedDNS client.DNSServerStatus
	if code != 0 || json.Unmarshal([]byte(statusJSON), &parsedDNS) != nil || !parsedDNS.SystemDNSActive || parsedDNS.PrivateForwarded != 11 {
		t.Fatalf("dns system status --json failed (code=%d): %s", code, statusJSON)
	}
	restoreJSON := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "dns", "system", "restore", "--json"))
	})
	var parsedRestore client.SystemDNSResult
	if code != 0 || json.Unmarshal([]byte(restoreJSON), &parsedRestore) != nil || !parsedRestore.Restored || parsedRestore.Active {
		t.Fatalf("dns system restore --json failed (code=%d): %s", code, restoreJSON)
	}

	// 4. nhctl config set Phase-4 DNS keys + validation
	mu.Lock()
	patches = nil
	mu.Unlock()
	for _, kv := range [][2]string{
		{"autoConfigureSystemDns", "true"},
		{"allowPrivateForward", "false"},
		{"privateDomains", "local,lan,corp.internal"},
		{"privateDomains", "none"},
	} {
		_ = captureStdout(t, func() {
			code = run(append(append([]string{}, base...), "config", "set", kv[0], kv[1]))
		})
		if code != 0 {
			t.Fatalf("config set %s=%s failed with code %d", kv[0], kv[1], code)
		}
	}
	mu.Lock()
	gotPatches := append([]map[string]any(nil), patches...)
	mu.Unlock()
	if len(gotPatches) != 4 {
		t.Fatalf("expected 4 config patches, got %d", len(gotPatches))
	}
	if ds, _ := gotPatches[0]["dnsServer"].(map[string]any); ds["autoConfigureSystemDns"] != true {
		t.Fatalf("unexpected autoConfigureSystemDns patch: %#v", gotPatches[0])
	}
	if ds, _ := gotPatches[1]["dnsServer"].(map[string]any); ds["allowPrivateForward"] != false {
		t.Fatalf("unexpected allowPrivateForward patch: %#v", gotPatches[1])
	}
	if ds, _ := gotPatches[2]["dnsServer"].(map[string]any); len(ds["privateDomains"].([]any)) != 3 {
		t.Fatalf("unexpected privateDomains patch: %#v", gotPatches[2])
	}
	if ds, _ := gotPatches[3]["dnsServer"].(map[string]any); len(ds["privateDomains"].([]any)) != 0 {
		t.Fatalf("expected privateDomains=none to clear list, got %#v", gotPatches[3])
	}

	// Reject wildcard privateDomains with exit 2
	if code := run(append(append([]string{}, base...), "config", "set", "privateDomains", "*.lan")); code != 2 {
		t.Fatalf("expected exit 2 for wildcard privateDomains, got %d", code)
	}
}

func TestPhase4CLICAFirefoxBundleGitAndCompletions(t *testing.T) {
	var mu sync.Mutex
	var ffApplied, ffRemoved bool
	mockBundle := "-----BEGIN CERTIFICATE-----\nPHASE4COMBINEDBUNDLE\n-----END CERTIFICATE-----\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 3,
				CA: client.CAStatus{
					Exists:                 true,
					Valid:                  true,
					SystemTrusted:          true,
					CertPath:               "/var/lib/nh/ca/root.pem",
					BundlePath:             "/var/lib/nh/ca/ca-bundle.pem",
					FirefoxPolicyInstalled: ffApplied && !ffRemoved,
					FirefoxPolicyPath:      "/etc/firefox/policies/policies.json",
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ca/bundle":
			w.Header().Set("Content-Type", "application/x-pem-file")
			_, _ = w.Write([]byte(mockBundle))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ca/firefox-policy":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.FirefoxPolicyResponse{
				PolicyJSON: `{"policies":{"Certificates":{"Install":["/var/lib/nh/ca/root.pem"]}}}`,
				Paths:      map[string]string{"linux": "/etc/firefox/policies/policies.json"},
				CertPath:   "/var/lib/nh/ca/root.pem",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ca/firefox-policy/apply":
			ffApplied = true
			ffRemoved = false
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.FirefoxPolicyApplyResponse{
				Applied:         true,
				Installed:       true,
				Path:            "/etc/firefox/policies/policies.json",
				CertPath:        "/var/lib/nh/ca/root.pem",
				Message:         "Firefox enterprise policy installed",
				RestartRequired: true,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ca/firefox-policy/remove":
			ffRemoved = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.FirefoxPolicyApplyResponse{
				Removed:         true,
				Installed:       false,
				Path:            "/etc/firefox/policies/policies.json",
				Message:         "Firefox enterprise policy removed",
				RestartRequired: true,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	base := []string{"--core-url", srv.URL, "--data-dir", t.TempDir()}

	// 1. nhctl ca firefox policy | apply | remove
	var code int
	polOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "firefox", "policy"))
	})
	if code != 0 || !strings.Contains(polOut, "policies.json") {
		t.Fatalf("ca firefox policy failed (code=%d): %s", code, polOut)
	}
	ffApplyOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "firefox", "apply"))
	})
	if code != 0 || !ffApplied || !strings.Contains(ffApplyOut, "applied=true") {
		t.Fatalf("ca firefox apply failed (code=%d): %s", code, ffApplyOut)
	}
	caStatusOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "status"))
	})
	if code != 0 || !strings.Contains(caStatusOut, "ca-bundle.pem") || !strings.Contains(caStatusOut, "firefoxPolicy=true") {
		t.Fatalf("ca status missing Phase-4 fields (code=%d):\n%s", code, caStatusOut)
	}
	ffRemJSON := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "firefox", "remove", "--json"))
	})
	var parsedFF client.FirefoxPolicyApplyResponse
	if code != 0 || json.Unmarshal([]byte(ffRemJSON), &parsedFF) != nil || !parsedFF.Removed {
		t.Fatalf("ca firefox remove --json failed (code=%d): %s", code, ffRemJSON)
	}

	// 2. nhctl ca bundle (stdout & --out)
	bundleStdout := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "bundle"))
	})
	if code != 0 || !strings.Contains(bundleStdout, "PHASE4COMBINEDBUNDLE") {
		t.Fatalf("ca bundle stdout failed (code=%d): %s", code, bundleStdout)
	}
	outFile := filepath.Join(t.TempDir(), "out-bundle.pem")
	bundleFileOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "bundle", "--out", outFile))
	})
	if code != 0 || !strings.Contains(bundleFileOut, "out-bundle.pem") {
		t.Fatalf("ca bundle --out failed (code=%d): %s", code, bundleFileOut)
	}
	savedBundle, err := os.ReadFile(outFile)
	if err != nil || string(savedBundle) != mockBundle {
		t.Fatalf("saved ca bundle mismatch: err=%v content=%q", err, string(savedBundle))
	}

	// 3. nhctl ca git status | apply [--bundle] | remove (with isolated mock git runner, zero host mutation)
	origGitMgr := cliGitCAManager
	defer func() { cliGitCAManager = origGitMgr }()

	gitCfg := map[string]string{}
	mockGitRunner := func(_ context.Context, args ...string) (string, string, int, error) {
		if len(args) == 1 && args[0] == "--version" {
			return "git version 2.47.0\n", "", 0, nil
		}
		if len(args) >= 4 && args[0] == "config" && args[1] == "--global" {
			switch args[2] {
			case "--get-all":
				if v, ok := gitCfg[args[5]]; ok {
					return v + "\x00", "", 0, nil
				}
				return "", "", 1, errors.New("exit status 1")
			case "--unset":
				delete(gitCfg, args[3])
				return "", "", 0, nil
			default:
				if len(args) == 4 {
					gitCfg[args[2]] = args[3]
					return "", "", 0, nil
				}
			}
		}
		return "", "bad args", 2, errors.New("bad args")
	}

	userCfgDir := t.TempDir()
	cliGitCAManager = &gitca.Manager{
		RunGit:        mockGitRunner,
		UserConfigDir: func() (string, error) { return userCfgDir, nil },
		GOOS:          "linux",
	}

	gitApplyOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "git", "apply"))
	})
	expectedBundle := filepath.Join(userCfgDir, "networkhelper", "ca-bundle.pem")
	if code != 0 || gitCfg["http.sslCAInfo"] != expectedBundle || !strings.Contains(gitApplyOut, "mode=bundle") {
		t.Fatalf("ca git apply failed (code=%d cfg=%#v): %s", code, gitCfg, gitApplyOut)
	}

	gitStatusJSON := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "git", "status", "--json"))
	})
	var parsedGitSt gitca.Status
	if code != 0 || json.Unmarshal([]byte(gitStatusJSON), &parsedGitSt) != nil || !parsedGitSt.Managed || parsedGitSt.ManagedMode != "bundle" {
		t.Fatalf("ca git status --json failed (code=%d): %s", code, gitStatusJSON)
	}

	// Custom unrelated sslCAInfo must NOT be clobbered on remove!
	gitCfg["http.sslCAInfo"] = "/custom/user/corp.pem"
	gitRemCustomJSON := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "git", "remove", "--json"))
	})
	var parsedRemCustom gitca.RemoveResult
	if code != 0 || json.Unmarshal([]byte(gitRemCustomJSON), &parsedRemCustom) != nil || !parsedRemCustom.PreservedCustomCAInfo || gitCfg["http.sslCAInfo"] != "/custom/user/corp.pem" {
		t.Fatalf("ca git remove clobbered custom sslCAInfo (code=%d cfg=%#v): %s", code, gitCfg, gitRemCustomJSON)
	}

	// Windows prefers schannel by default, --bundle switches to bundle
	cliGitCAManager.GOOS = "windows"
	delete(gitCfg, "http.sslCAInfo")
	winApplyOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "git", "apply"))
	})
	if code != 0 || gitCfg["http.sslBackend"] != "schannel" || !strings.Contains(winApplyOut, "mode=schannel") {
		t.Fatalf("windows ca git apply failed (code=%d cfg=%#v): %s", code, gitCfg, winApplyOut)
	}
	winBundleOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "git", "apply", "--bundle"))
	})
	if code != 0 || gitCfg["http.sslCAInfo"] != expectedBundle || !strings.Contains(winBundleOut, "mode=bundle") {
		t.Fatalf("windows ca git apply --bundle failed (code=%d cfg=%#v): %s", code, gitCfg, winBundleOut)
	}
	_ = captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "ca", "git", "remove"))
	})
	if code != 0 || gitCfg["http.sslCAInfo"] != "" || gitCfg["http.sslBackend"] != "" {
		t.Fatalf("windows ca git remove failed (code=%d cfg=%#v)", code, gitCfg)
	}

	// 4. All 4 shell completions include Phase-4 commands, strategies & config keys
	for _, sh := range []string{"bash", "zsh", "fish", "powershell"} {
		comp := captureStdout(t, func() {
			code = run([]string{"completion", sh})
		})
		if code != 0 {
			t.Fatalf("completion %s failed: %d", sh, code)
		}
		for _, want := range []string{"ech", "system", "firefox", "git", "bundle", "autoConfigureSystemDns", "allowPrivateForward", "privateDomains"} {
			if !strings.Contains(comp, want) {
				t.Fatalf("completion %s missing %q", sh, want)
			}
		}
	}
}
