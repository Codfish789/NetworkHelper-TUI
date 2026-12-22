package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

func TestPhase1SubTogglePreviewLogsDownloadAndConfigCommands(t *testing.T) {
	var (
		subEnabled       = true
		lastSubPatch     client.SubscriptionPatch
		lastPreviewReq   client.ProbeJobRequest
		committedPlanID  string
		commitShouldFail bool
		lastDownloadFile string
		lastConfigPatch  map[string]any
		cfgVersion       int64 = 7
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/subscriptions":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.SubscriptionsResponse{
				Version: 1,
				Subscriptions: []client.Subscription{
					{ID: "sub1", Name: "Community", URL: "https://example.com/rules.yaml", Enabled: subEnabled},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/subscriptions/sub1":
			_ = json.NewDecoder(r.Body).Decode(&lastSubPatch)
			if lastSubPatch.Enabled != nil {
				subEnabled = *lastSubPatch.Enabled
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.SubscriptionsResponse{
				Version: 2,
				Subscriptions: []client.Subscription{
					{ID: "sub1", Name: "Community", URL: "https://example.com/rules.yaml", Enabled: subEnabled},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/apply/previews":
			_ = json.NewDecoder(r.Body).Decode(&lastPreviewReq)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"jobId":"jp1","kind":"preview","status":"completed"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/jobs/jp1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"jobId":"jp1","kind":"preview","status":"completed",
				"report":{
					"planId":"plan-99",
					"mode":"ip",
					"entries":[{"domain":"github.com","ip":"140.82.121.4","ruleId":"r1"}],
					"changes":[{"action":"replace","domain":"github.com","oldIp":"1.1.1.1","newIp":"140.82.121.4"}],
					"summary":{"added":0,"replaced":1,"removed":0,"unchanged":0},
					"warnings":["sample warning"]
				}
			}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/apply/previews/plan-99/commit":
			committedPlanID = "plan-99"
			w.Header().Set("Content-Type", "application/json")
			if commitShouldFail {
				_, _ = io.WriteString(w, `{"action":"apply","success":false,"hostsCommitted":false,"planId":"plan-99","warnings":["permission denied"]}`)
				return
			}
			_, _ = io.WriteString(w, `{"action":"apply","success":true,"hostsCommitted":true,"entryCount":1,"planId":"plan-99","flush":{"status":"ok"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/logs/download":
			lastDownloadFile = r.URL.Query().Get("file")
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "2026-12-21 INFO core: boot ok\n")
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"configVersion": cfgVersion,
				"config": map[string]any{
					"proxy": map[string]any{
						"listen":                   "127.0.0.1:443",
						"httpListen":               "127.0.0.1:80",
						"responseHeaderTimeoutSec": 120,
					},
					"hosts":     map[string]any{"loopbackIP": "127.0.0.1"},
					"probe":     map[string]any{"preferFamily": "dual"},
					"scheduler": map[string]any{"refreshOnStartup": false},
					"logging":   map[string]any{"maxFileMB": 10, "maxBackups": 5},
					"dnsServer": map[string]any{"enabled": false, "listen": "127.0.0.1:53"},
				},
				"proxy":     map[string]any{"listen": "127.0.0.1:443", "httpListen": "127.0.0.1:80"},
				"hosts":     map[string]any{"loopbackIP": "127.0.0.1"},
				"scheduler": map[string]any{"refreshOnStartup": false},
				"logging":   map[string]any{"maxFileMB": 10, "maxBackups": 5},
				"dnsServer": map[string]any{"enabled": false, "listen": "127.0.0.1:53"},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			lastConfigPatch = nil
			_ = json.NewDecoder(r.Body).Decode(&lastConfigPatch)
			cfgVersion++
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	base := []string{"--core-url", srv.URL}

	// 1. nhctl sub toggle
	if code := run(append(append([]string{}, base...), "sub", "toggle", "sub1", "off")); code != 0 {
		t.Fatalf("sub toggle off exited %d", code)
	}
	if lastSubPatch.Enabled == nil || *lastSubPatch.Enabled {
		t.Fatalf("expected sub toggle off to patch enabled=false, got %+v", lastSubPatch)
	}
	// Single-arg flip: false -> true
	if code := run(append(append([]string{}, base...), "sub", "toggle", "sub1")); code != 0 {
		t.Fatalf("sub toggle flip exited %d", code)
	}
	if lastSubPatch.Enabled == nil || !*lastSubPatch.Enabled {
		t.Fatalf("expected single-arg flip to patch enabled=true, got %+v", lastSubPatch)
	}
	if code := run(append(append([]string{}, base...), "sub", "toggle", "sub1", "maybe")); code != 2 {
		t.Fatalf("expected invalid bool to exit 2, got %d", code)
	}

	// 2. nhctl preview (plan only, then --commit)
	prevOut := captureStdout(t, func() {
		if code := run(append(append([]string{}, base...), "preview", "--fresh", "--speed", "r1")); code != 0 {
			t.Errorf("preview exited %d", code)
		}
	})
	if !lastPreviewReq.Fresh || !lastPreviewReq.WithSpeed || len(lastPreviewReq.RuleIDs) != 1 || lastPreviewReq.RuleIDs[0] != "r1" {
		t.Fatalf("unexpected preview request: %+v", lastPreviewReq)
	}
	if committedPlanID != "" {
		t.Fatalf("preview without --commit must not commit plan")
	}
	if !strings.Contains(prevOut, "plan-99") || !strings.Contains(prevOut, "github.com") {
		t.Fatalf("expected plan summary in preview stdout, got:\n%s", prevOut)
	}

	commitOut := captureStdout(t, func() {
		if code := run(append(append([]string{}, base...), "preview", "--commit", "--json")); code != 0 {
			t.Errorf("preview --commit exited %d", code)
		}
	})
	if committedPlanID != "plan-99" || !strings.Contains(commitOut, `"planId": "plan-99"`) {
		t.Fatalf("expected committed plan-99 JSON output, got plan=%q out=%s", committedPlanID, commitOut)
	}

	commitShouldFail = true
	if code := run(append(append([]string{}, base...), "preview", "--commit")); code != 1 {
		t.Fatalf("expected failed preview commit to exit 1, got %d", code)
	}
	commitShouldFail = false

	// 3. nhctl logs download (stdout and -o file)
	dlStdout := captureStdout(t, func() {
		if code := run(append(append([]string{}, base...), "logs", "download", "--file", "core.log.1")); code != 0 {
			t.Errorf("logs download stdout exited %d", code)
		}
	})
	if lastDownloadFile != "core.log.1" || !strings.Contains(dlStdout, "boot ok") {
		t.Fatalf("unexpected logs download stdout: file=%q out=%q", lastDownloadFile, dlStdout)
	}

	dlPath := filepath.Join(t.TempDir(), "downloaded.log")
	dlJSON := captureStdout(t, func() {
		if code := run(append(append([]string{}, base...), "logs", "download", "--file", "core.log", "-o", dlPath, "--json")); code != 0 {
			t.Errorf("logs download -o exited %d", code)
		}
	})
	if !strings.Contains(dlJSON, `"downloaded": true`) {
		t.Fatalf("expected downloaded JSON output, got %s", dlJSON)
	}
	rawLog, err := os.ReadFile(dlPath)
	if err != nil || !strings.Contains(string(rawLog), "boot ok") {
		t.Fatalf("expected downloaded log content at %s, err=%v content=%q", dlPath, err, string(rawLog))
	}

	// 4. nhctl config show
	cfgShowOut := captureStdout(t, func() {
		if code := run(append(append([]string{}, base...), "config", "show")); code != 0 {
			t.Errorf("config show exited %d", code)
		}
	})
	for _, k := range supportedConfigSetKeys {
		if !strings.Contains(cfgShowOut, k) {
			t.Fatalf("expected config show to display key %q:\n%s", k, cfgShowOut)
		}
	}

	// 5. nhctl config set for all 10 supported knobs
	setCases := []struct {
		key   string
		val   string
		check func(t *testing.T, patch map[string]any)
	}{
		{"proxyListen", "127.0.0.1:10443", func(t *testing.T, p map[string]any) {
			if p["proxyListen"] != "127.0.0.1:10443" {
				t.Fatalf("unexpected proxyListen patch: %+v", p)
			}
		}},
		{"proxyHttpListen", "off", func(t *testing.T, p map[string]any) {
			if p["proxyHttpListen"] != "off" {
				t.Fatalf("unexpected proxyHttpListen patch: %+v", p)
			}
		}},
		{"proxyHttpListen", "127.0.0.1:10080", func(t *testing.T, p map[string]any) {
			if p["proxyHttpListen"] != "127.0.0.1:10080" {
				t.Fatalf("unexpected proxyHttpListen patch: %+v", p)
			}
		}},
		{"loopbackIP", "127.0.10.1", func(t *testing.T, p map[string]any) {
			if p["loopbackIP"] != "127.0.10.1" {
				t.Fatalf("unexpected loopbackIP patch: %+v", p)
			}
		}},
		{"preferFamily", "ipv6", func(t *testing.T, p map[string]any) {
			if p["preferFamily"] != "ipv6" {
				t.Fatalf("unexpected preferFamily patch: %+v", p)
			}
		}},
		{"refreshOnStartup", "true", func(t *testing.T, p map[string]any) {
			if p["refreshOnStartup"] != true {
				t.Fatalf("unexpected refreshOnStartup patch: %+v", p)
			}
		}},
		{"logMaxFileMB", "25", func(t *testing.T, p map[string]any) {
			if p["logMaxFileMB"] != float64(25) {
				t.Fatalf("unexpected logMaxFileMB patch: %+v", p)
			}
		}},
		{"logMaxBackups", "8", func(t *testing.T, p map[string]any) {
			if p["logMaxBackups"] != float64(8) {
				t.Fatalf("unexpected logMaxBackups patch: %+v", p)
			}
		}},
		{"proxyResponseHeaderTimeoutSec", "90", func(t *testing.T, p map[string]any) {
			if p["proxyResponseHeaderTimeoutSec"] != float64(90) {
				t.Fatalf("unexpected proxyResponseHeaderTimeoutSec patch: %+v", p)
			}
		}},
		{"dnsServerEnabled", "on", func(t *testing.T, p map[string]any) {
			ds, _ := p["dnsServer"].(map[string]any)
			if ds["enabled"] != true {
				t.Fatalf("unexpected dnsServerEnabled patch: %+v", p)
			}
		}},
		{"dnsServerListen", "127.0.0.1:5353", func(t *testing.T, p map[string]any) {
			ds, _ := p["dnsServer"].(map[string]any)
			if ds["listen"] != "127.0.0.1:5353" {
				t.Fatalf("unexpected dnsServerListen patch: %+v", p)
			}
		}},
	}
	for _, tc := range setCases {
		wantVer := float64(cfgVersion)
		if code := run(append(append([]string{}, base...), "config", "set", tc.key, tc.val)); code != 0 {
			t.Fatalf("config set %s %s exited %d", tc.key, tc.val, code)
		}
		if lastConfigPatch["expectedVersion"] != wantVer {
			t.Fatalf("config set %s: expected expectedVersion=%v, got %+v", tc.key, wantVer, lastConfigPatch)
		}
		tc.check(t, lastConfigPatch)
	}

	// Invalid config set inputs must fail fast with exit code 2 (including non-loopback addresses).
	for _, bad := range [][2]string{
		{"proxyListen", "0.0.0.0:443"},
		{"proxyHttpListen", "0.0.0.0:80"},
		{"loopbackIP", "192.168.1.10"},
		{"dnsServerListen", "0.0.0.0:53"},
		{"preferFamily", "ipv9"},
		{"refreshOnStartup", "maybe"},
		{"logMaxFileMB", "500"},
		{"logMaxBackups", "99"},
		{"proxyResponseHeaderTimeoutSec", "99999"},
		{"unknownKey", "1"},
	} {
		if code := run(append(append([]string{}, base...), "config", "set", bad[0], bad[1])); code != 2 {
			t.Fatalf("expected config set %s %s to exit 2, got %d", bad[0], bad[1], code)
		}
	}
}

func TestShellCompletionsPhase1ParityAndNoResolversList(t *testing.T) {
	for _, sh := range []string{"bash", "zsh", "fish", "powershell"} {
		script, ok := renderCompletionScript(sh)
		if !ok {
			t.Fatalf("renderCompletionScript(%q) returned false", sh)
		}
		// Must NOT advertise nonexistent `resolvers list`!
		for _, forbidden := range []string{"list bench", "'list','bench'"} {
			if strings.Contains(script, forbidden) {
				t.Errorf("%s completion still advertises nonexistent resolvers %q", sh, forbidden)
			}
		}
		for _, want := range []string{
			"preview",
			"config",
			"test",
			"download",
			"toggle",
			"custom-ips",
			"persist",
			"webui-trust-proxy",
			"proxyListen",
			"dnsServerListen",
		} {
			if !strings.Contains(script, want) {
				t.Errorf("%s completion missing expected token %q", sh, want)
			}
		}
		if sh == "fish" {
			if !strings.Contains(script, "-l webui-trust-proxy") {
				t.Errorf("fish completion missing '-l webui-trust-proxy'")
			}
		} else if !strings.Contains(script, "--webui-trust-proxy") {
			t.Errorf("%s completion missing '--webui-trust-proxy'", sh)
		}
		// speed-test must include `set`
		if !strings.Contains(script, "run set config") && !strings.Contains(script, "'run','set','config'") {
			t.Errorf("%s completion missing 'set' subcommand for speed-test", sh)
		}
	}
}

func TestWebUIServiceInstallOptionsValidation(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Without explicit --webui-listen: Listen stays empty so webui.json governs bind settings.
	parsed, err := parseCLIArgs([]string{"--data-dir", tmpDir, "webui", "service", "install"})
	if err != nil {
		t.Fatalf("parseCLIArgs: %v", err)
	}
	opts, code, err := prepareWebUIServiceInstallOptions(parsed.g, parsed.seen, parsed.subArgs[2:])
	if err != nil || code != 0 {
		t.Fatalf("expected default install options to succeed, code=%d err=%v", code, err)
	}
	if opts.Listen != "" {
		t.Fatalf("expected empty opts.Listen when --webui-listen omitted, got %q", opts.Listen)
	}

	// 2. Explicit non-loopback listen WITHOUT --allow-lan must be rejected.
	parsedBadLAN, err := parseCLIArgs([]string{"--data-dir", tmpDir, "--webui-listen", "0.0.0.0:35567", "webui", "service", "install"})
	if err != nil {
		t.Fatalf("parseCLIArgs: %v", err)
	}
	if _, code, err := prepareWebUIServiceInstallOptions(parsedBadLAN.g, parsedBadLAN.seen, parsedBadLAN.subArgs[2:]); err == nil || code != 2 {
		t.Fatalf("expected non-loopback without --allow-lan to fail with code 2, got code=%d err=%v", code, err)
	}

	// 3. Explicit non-loopback listen WITH --allow-lan succeeds when webui.json defaults to requireAuth=true.
	parsedLAN, err := parseCLIArgs([]string{"--data-dir", tmpDir, "--webui-listen", "0.0.0.0:35567", "--allow-lan", "--webui-trust-proxy", "webui", "service", "install"})
	if err != nil {
		t.Fatalf("parseCLIArgs: %v", err)
	}
	optsLAN, code, err := prepareWebUIServiceInstallOptions(parsedLAN.g, parsedLAN.seen, parsedLAN.subArgs[2:])
	if err != nil || code != 0 {
		t.Fatalf("expected LAN install with --allow-lan to succeed, code=%d err=%v", code, err)
	}
	if optsLAN.Listen != "0.0.0.0:35567" || !optsLAN.AllowLAN || !optsLAN.TrustProxy {
		t.Fatalf("unexpected LAN options: %+v", optsLAN)
	}

	// 4. --webui-auth=false is refused for service install.
	parsedNoAuth, err := parseCLIArgs([]string{"--data-dir", tmpDir, "--webui-auth=false", "webui", "service", "install"})
	if err != nil {
		t.Fatalf("parseCLIArgs: %v", err)
	}
	if _, code, err := prepareWebUIServiceInstallOptions(parsedNoAuth.g, parsedNoAuth.seen, parsedNoAuth.subArgs[2:]); err == nil || code != 2 {
		t.Fatalf("expected --webui-auth=false to fail with code 2, got code=%d err=%v", code, err)
	}

	// 5. --allow-lan with webui.json having requireAuth=false fails closed!
	unauthDir := t.TempDir()
	cfg := webui.DefaultConfig()
	cfg.RequireAuth = false
	if err := webui.SaveConfig(filepath.Join(unauthDir, "webui.json"), cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	parsedFailClosed, err := parseCLIArgs([]string{"--data-dir", unauthDir, "--webui-listen", "0.0.0.0:35567", "--allow-lan", "webui", "service", "install"})
	if err != nil {
		t.Fatalf("parseCLIArgs: %v", err)
	}
	if _, code, err := prepareWebUIServiceInstallOptions(parsedFailClosed.g, parsedFailClosed.seen, parsedFailClosed.subArgs[2:]); err == nil || code != 2 {
		t.Fatalf("expected --allow-lan with requireAuth=false in webui.json to fail closed with code 2, got code=%d err=%v", code, err)
	}
}
