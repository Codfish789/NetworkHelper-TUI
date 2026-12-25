package main

import (
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

func TestPhase3CLIProxyStatsHistoryAlertsAndRulesSubPatch(t *testing.T) {
	var mu sync.Mutex
	var lastConfigPatch map[string]any
	var lastRulePatch map[string]any
	var lastRulePatchID string
	var lastSubPatch map[string]any
	var lastSubPatchID string
	var statsCleared bool
	var alertTested bool
	var proxyStarted bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 7,
				Info:          client.CoreInfo{Version: "1.7.0", OS: "linux", Arch: "amd64", Mode: "user"},
				Modes:         client.ModeStatus{HostsOptimize: true, SNIGuard: true, EffectiveMode: "combined"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "ip", Writable: true, EntryCount: 5},
				Proxy:         client.ProxyStatus{Running: true, Listen: "127.0.0.1:443", SNIMode: "passthrough", ForwardListen: "127.0.0.1:10808", BlockQUIC: true, ExtraPorts: []int{8443}},
				DNSServer:     client.DNSServerStatus{Enabled: true, Running: true, Listen: "127.0.0.1:5353", Queries: 12, RuleHits: 4},
				Alerts:        client.AlertsStatus{Enabled: true, Provider: "telegram", URLConfigured: true, TokenConfigured: true, SentCount: 3, FailedCount: 1},
				Config: map[string]any{
					"hosts": map[string]any{"loopbackIP": "127.0.0.1", "dualStackLoopback": true},
					"proxy": map[string]any{"listen": "127.0.0.1:443", "forwardListen": "127.0.0.1:10808", "extraPorts": []int{8443}, "blockQuic": true, "allowAll": false},
					"probe": map[string]any{"timeoutMs": 2500, "concurrency": 16, "samples": 3, "rounds": 1},
					"score": map[string]any{"latencyWeight": 0.7, "speedWeight": 0.3},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/proxy/stats":
			_ = json.NewEncoder(w).Encode(client.ProxyDomainStatsResponse{
				TotalBytesIn:  4096,
				TotalBytesOut: 2048,
				SNIHits:       map[string]int64{"passthrough": 9, "fragment": 2},
				Items: []client.DomainTrafficStat{
					{Host: "github.com", Requests: 11, Successes: 10, Errors: 1, CATrustErrors: 0, BytesIn: 4096, BytesOut: 2048, AvgLatencyMs: 24.5, LastSNIMode: "passthrough", LastUpstreamIP: "140.82.121.4"},
				},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/proxy/stats":
			statsCleared = true
			_ = json.NewEncoder(w).Encode(map[string]any{"reset": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/diagnostics/history":
			_ = json.NewEncoder(w).Encode(client.DiagnosticsHistoryResponse{
				Points: []client.ProbeHistoryPoint{
					{Timestamp: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC), Kind: "probe", TotalRules: 10, OKRules: 9, NoCandidate: 1, AvgLatencyMs: 21.4, AvgSpeedKBps: 1536, EntryCount: 9},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/alerts/test":
			alertTested = true
			_ = json.NewEncoder(w).Encode(client.AlertTestResponse{Sent: true, Provider: "telegram", StatusCode: 200})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			lastConfigPatch = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&lastConfigPatch)
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 8})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/rules/"):
			lastRulePatchID = strings.TrimPrefix(r.URL.Path, "/api/v1/rules/")
			lastRulePatch = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&lastRulePatch)
			_ = json.NewEncoder(w).Encode(client.RulesResponse{Version: 9})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/subscriptions/"):
			lastSubPatchID = strings.TrimPrefix(r.URL.Path, "/api/v1/subscriptions/")
			lastSubPatch = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&lastSubPatch)
			_ = json.NewEncoder(w).Encode(client.SubscriptionsResponse{Version: 4})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/proxy/start":
			proxyStarted = true
			_ = json.NewEncoder(w).Encode(client.ProxyStatus{Running: true, Listen: "127.0.0.1:443", SNIMode: "passthrough"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	base := []string{"--core-url", srv.URL, "--data-dir", t.TempDir()}

	// 1. nhctl proxy stats (table + JSON + --clear)
	var code int
	out := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "proxy", "stats", "--limit", "10"))
	})
	if code != 0 || !strings.Contains(out, "github.com") || !strings.Contains(out, "passthrough") {
		t.Fatalf("proxy stats table failed (code=%d): %s", code, out)
	}
	jsonOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "proxy", "stats", "--json"))
	})
	if code != 0 {
		t.Fatalf("proxy stats --json failed: %d", code)
	}
	var parsedStats client.ProxyDomainStatsResponse
	if err := json.Unmarshal([]byte(jsonOut), &parsedStats); err != nil || len(parsedStats.Items) != 1 {
		t.Fatalf("proxy stats --json invalid: %v (%s)", err, jsonOut)
	}
	clearOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "proxy", "stats", "--clear"))
	})
	if code != 0 || !statsCleared || !strings.Contains(strings.ToLower(clearOut), "cleared") {
		t.Fatalf("proxy stats --clear failed (code=%d cleared=%v): %s", code, statsCleared, clearOut)
	}

	// 2. nhctl history [--limit N] (human-readable + JSON)
	histOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "history", "--limit", "10"))
	})
	if code != 0 || !strings.Contains(histOut, "21.4ms") || !strings.Contains(histOut, "probe") {
		t.Fatalf("history table failed (code=%d): %s", code, histOut)
	}
	histJSON := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "history", "--json"))
	})
	var parsedHist client.DiagnosticsHistoryResponse
	if code != 0 || json.Unmarshal([]byte(histJSON), &parsedHist) != nil || len(parsedHist.Points) != 1 {
		t.Fatalf("history --json failed (code=%d): %s", code, histJSON)
	}

	// 3. nhctl alerts status | set | test
	tokFile := filepath.Join(t.TempDir(), "alert.tok")
	if err := os.WriteFile(tokFile, []byte("bot-secret-token-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setCLITestFilePrivate(t, tokFile)
	alStatus := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "alerts", "status"))
	})
	if code != 0 || !strings.Contains(alStatus, "telegram") || !strings.Contains(alStatus, "sent=3") {
		t.Fatalf("alerts status failed (code=%d): %s", code, alStatus)
	}
	alSetOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...),
			"alerts", "set",
			"--enabled", "true",
			"--provider", "telegram",
			"--url", "https://api.telegram.org/bot",
			"--token-file", tokFile,
			"--chat-id", "-100999",
			"--events", "health_fail,ca_expiring",
			"--cooldown", "120"))
	})
	if code != 0 || strings.HasPrefix(strings.TrimSpace(alSetOut), "{") {
		t.Fatalf("alerts set non-JSON failed or printed raw JSON (code=%d): %s", code, alSetOut)
	}
	mu.Lock()
	alertsPatch, _ := lastConfigPatch["alerts"].(map[string]any)
	mu.Unlock()
	if alertsPatch == nil || alertsPatch["provider"] != "telegram" || alertsPatch["token"] != "bot-secret-token-value" || alertsPatch["chatId"] != "-100999" {
		t.Fatalf("unexpected alerts config patch: %#v", lastConfigPatch)
	}
	alTestOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "alerts", "test"))
	})
	if code != 0 || !alertTested || !strings.Contains(alTestOut, "HTTP 200") {
		t.Fatalf("alerts test failed (code=%d tested=%v): %s", code, alertTested, alTestOut)
	}

	// 4. nhctl rules patch <id>
	rpOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...),
			"rules", "patch", "github",
			"--sni-mode", "fragment",
			"--mode", "combined",
			"--prefer-family", "ipv4",
			"--cdn-provider", "google-gfe",
			"--custom-sni", "sni.example.com",
			"--exclude", "a.example.com,b.example.com",
			"--tls-check", "true",
			"--port", "8443"))
	})
	if code != 0 || lastRulePatchID != "github" || strings.HasPrefix(strings.TrimSpace(rpOut), "{") {
		t.Fatalf("rules patch failed (code=%d id=%q): %s", code, lastRulePatchID, rpOut)
	}
	if lastRulePatch["sniMode"] != "fragment" || lastRulePatch["cdnProvider"] != "google-gfe" || lastRulePatch["customSni"] != "sni.example.com" {
		t.Fatalf("unexpected rules patch body: %#v", lastRulePatch)
	}

	// 5. nhctl sub toggle & sub edit
	subToggleOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "sub", "toggle", "pack-1", "off"))
	})
	if code != 0 || lastSubPatchID != "pack-1" || lastSubPatch["enabled"] != false {
		t.Fatalf("sub toggle failed (code=%d id=%q body=%#v): %s", code, lastSubPatchID, lastSubPatch, subToggleOut)
	}
	subEditOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...),
			"sub", "edit", "pack-1",
			"--name", "Updated Pack",
			"--url", "https://example.com/pack.yaml",
			"--interval", "7200",
			"--auto-apply", "true",
			"--group-prefix", "Cloud"))
	})
	if code != 0 || lastSubPatchID != "pack-1" || lastSubPatch["name"] != "Updated Pack" || lastSubPatch["groupPrefix"] != "Cloud" || strings.HasPrefix(strings.TrimSpace(subEditOut), "{") {
		t.Fatalf("sub edit failed (code=%d body=%#v): %s", code, lastSubPatch, subEditOut)
	}

	// 6. Non-JSON write command human-readable formatting (proxy start)
	pxOut := captureStdout(t, func() {
		code = run(append(append([]string{}, base...), "proxy", "start"))
	})
	if code != 0 || !proxyStarted || strings.HasPrefix(strings.TrimSpace(pxOut), "{") {
		t.Fatalf("expected human-readable proxy start output (code=%d): %s", code, pxOut)
	}
}

func TestPhase3CLIConfigSetWebUIConfigTLSInitAndCompletions(t *testing.T) {
	var mu sync.Mutex
	patches := []map[string]any{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{ConfigVersion: 11})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			patches = append(patches, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 12})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	base := []string{"--core-url", srv.URL, "--data-dir", dataDir}

	// 1. Extended nhctl config set keys (all 11 Phase-3 keys)
	validPairs := [][2]string{
		{"forwardListen", "127.0.0.1:10808"},
		{"extraPorts", "8443,9443"},
		{"blockQuic", "true"},
		{"dualStackLoopback", "true"},
		{"probeTimeoutMs", "3000"},
		{"probeConcurrency", "24"},
		{"probeSamples", "4"},
		{"probeRounds", "2"},
		{"scoreLatencyWeight", "0.6"},
		{"scoreSpeedWeight", "0.4"},
		{"proxyAllowAll", "false"},
	}
	for _, kv := range validPairs {
		var code int
		_ = captureStdout(t, func() {
			code = run(append(append([]string{}, base...), "config", "set", kv[0], kv[1]))
		})
		if code != 0 {
			t.Fatalf("config set %s=%s failed with code %d", kv[0], kv[1], code)
		}
	}
	if len(patches) != len(validPairs) {
		t.Fatalf("expected %d config patches, got %d", len(validPairs), len(patches))
	}
	if patches[0]["proxyForwardListen"] != "127.0.0.1:10808" {
		t.Fatalf("unexpected forwardListen patch: %#v", patches[0])
	}
	if patches[2]["proxyBlockQuic"] != true {
		t.Fatalf("unexpected blockQuic patch: %#v", patches[2])
	}

	// Reject non-loopback forwardListen strictly (single-machine invariant!)
	if code := run(append(append([]string{}, base...), "config", "set", "forwardListen", "0.0.0.0:10808")); code != 2 {
		t.Fatalf("expected exit 2 for non-loopback forwardListen, got %d", code)
	}

	// 2. nhctl webui config set & show
	var code int
	cfgSetOut := captureStdout(t, func() {
		code = run([]string{
			"--data-dir", dataDir,
			"webui", "config", "set",
			"--listen", "127.0.0.1:35999",
			"--allow-lan", "false",
			"--auth", "true",
			"--trust-proxy", "true",
			"--persist-core", "true",
			"--auto-check-updates", "false",
		})
	})
	if code != 0 || !strings.Contains(cfgSetOut, "127.0.0.1:35999") {
		t.Fatalf("webui config set failed (code=%d): %s", code, cfgSetOut)
	}
	loadedCfg, err := webui.LoadConfig(filepath.Join(dataDir, "webui.json"))
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if loadedCfg.Listen != "127.0.0.1:35999" || !loadedCfg.TrustProxy || !loadedCfg.PersistCore || loadedCfg.AutoCheckUpdates == nil || *loadedCfg.AutoCheckUpdates {
		t.Fatalf("unexpected saved webui config: %+v", loadedCfg)
	}
	cfgShowJSON := captureStdout(t, func() {
		code = run([]string{"--data-dir", dataDir, "webui", "config", "show", "--json"})
	})
	if code != 0 || !strings.Contains(cfgShowJSON, `"127.0.0.1:35999"`) {
		t.Fatalf("webui config show --json failed (code=%d): %s", code, cfgShowJSON)
	}

	// 3. nhctl webui tls-init
	tlsDir := filepath.Join(t.TempDir(), "tls")
	tlsOut := captureStdout(t, func() {
		code = run([]string{"webui", "tls-init", "--out-dir", tlsDir, "--hosts", "127.0.0.1,localhost,lan.example.local", "--json"})
	})
	if code != 0 {
		t.Fatalf("webui tls-init failed (code=%d): %s", code, tlsOut)
	}
	var tlsRes webui.SelfSignedTLSResult
	if err := json.Unmarshal([]byte(tlsOut), &tlsRes); err != nil {
		t.Fatalf("decode tls-init json: %v (%s)", err, tlsOut)
	}
	if _, err := tls.LoadX509KeyPair(tlsRes.CertPath, tlsRes.KeyPath); err != nil {
		t.Fatalf("LoadX509KeyPair failed: %v", err)
	}
	certPEM, err := os.ReadFile(tlsRes.CertPath)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(certPEM)
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cert.PublicKey.(*ecdsa.PublicKey); !ok {
		t.Fatalf("expected ECDSA public key, got %T", cert.PublicKey)
	}

	// 4. All 4 shell completions include Phase-3 commands & config keys
	for _, sh := range []string{"bash", "zsh", "fish", "powershell"} {
		comp := captureStdout(t, func() {
			code = run([]string{"completion", sh})
		})
		if code != 0 {
			t.Fatalf("completion %s failed: %d", sh, code)
		}
		for _, want := range []string{"history", "alerts", "tls-init", "forwardListen", "blockQuic", "dualStackLoopback"} {
			if !strings.Contains(comp, want) {
				t.Fatalf("completion %s missing %q", sh, want)
			}
		}
	}
}
