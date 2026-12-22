package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

func TestScriptedTUISessionToggleAndQuit(t *testing.T) {
	toggled := false
	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				Info:   client.CoreInfo{Version: "1.0.0", OS: "linux", Arch: "amd64", Mode: "service"},
				Hosts:  client.HostsStatus{Path: "/etc/hosts", Mode: "ip", Writable: true, EntryCount: 2},
				Rules:  []client.Rule{{ID: "steam-store", Name: "Steam Store", Group: "Steam", Enabled: !toggled, Domains: []string{"store.steampowered.com"}}},
				Groups: []client.RuleGroup{{Name: "Steam", Total: 1, Enabled: 1}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/rules":
			_ = json.NewEncoder(w).Encode(client.RulesResponse{
				Version: 1,
				Rules:   []client.Rule{{ID: "steam-store", Name: "Steam Store", Group: "Steam", Enabled: !toggled, Domains: []string{"store.steampowered.com"}}},
				Groups:  []client.RuleGroup{{Name: "Steam", Total: 1, Enabled: 1}},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/rules/steam-store":
			toggled = true
			_ = json.NewEncoder(w).Encode(client.RulesResponse{Version: 2})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	var out bytes.Buffer
	// Scripted input: 1 (Rules) -> 1 (toggle rule #1) -> b (back) -> g (switch EN->ZH) -> q (quit)
	app := New(Options{
		In:          strings.NewReader("1\n1\nb\ng\nq\n"),
		Out:         &out,
		Client:      cli,
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app.Run(context.Background()); err != nil {
		t.Fatalf("TUI session failed: %v", err)
	}
	if !toggled {
		t.Fatalf("expected rule toggle PATCH to be called during scripted TUI session")
	}
	if !strings.Contains(out.String(), "NetworkHelper-TUI 终端控制台") {
		t.Fatalf("expected ZH-CN dashboard after pressing 'g'")
	}
}

func TestTUINilClientDefaultAndTerminalSanitization(t *testing.T) {
	// Point CoreIPC at a non-existent isolated local IPC path so the nil-client test exercises
	// default ClientProvider initialization without probing a live host Core on :35566.
	isolatedIPC := filepath.Join(t.TempDir(), "nh-unit-test-nonexistent.sock")
	if runtime.GOOS == "windows" {
		isolatedIPC = `\\.\pipe\nh-tui-unit-test-nonexistent`
	}

	// New(Options{}) with nil Client/ClientProvider must not panic when quitting cleanly.
	var out bytes.Buffer
	app := New(Options{
		In:          strings.NewReader("q\n"),
		Out:         &out,
		CoreIPC:     isolatedIPC,
		DataDir:     t.TempDir(),
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app.Run(context.Background()); err != nil {
		t.Fatalf("expected clean exit with nil client/provider, got err: %v", err)
	}

	// Verify ANSI CSI/OSC escape sequences and C0/C1 control characters are stripped while preserving UTF-8.
	raw := "\x1b[31mRED\x1b[0m\x1b]0;evil-title\x07你好世界\x00\x07日本語"
	got := sanitizeTerminalText(raw)
	want := "RED你好世界日本語"
	if got != want {
		t.Fatalf("sanitizeTerminalText(%q) = %q, want %q", raw, got, want)
	}
}

func TestTUIProxySNIModeAndCloudflareCustomIPsAndSanitizedSubs(t *testing.T) {
	var gotSNIMode string
	var gotCFIPs []string
	restartRequired := false

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 3,
				Info:          client.CoreInfo{Version: "1.2.0", OS: "linux", Arch: "amd64", Mode: "user"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "ip", Writable: true},
				Proxy:         client.ProxyStatus{Running: true, Listen: "127.0.0.1:443", SNIMode: "auto", RestartRequired: restartRequired},
				Cloudflare:    client.CloudflarePoolStatus{Enabled: true, CustomIPs: gotCFIPs},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if v, ok := body["proxySniMode"].(string); ok {
				gotSNIMode = v
				restartRequired = true
			}
			if arr, ok := body["cloudflareCustomIPs"].([]any); ok {
				gotCFIPs = nil
				for _, x := range arr {
					if s, ok := x.(string); ok {
						gotCFIPs = append(gotCFIPs, s)
					}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 4})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/subscriptions":
			_ = json.NewEncoder(w).Encode(client.SubscriptionsResponse{
				Version: 1,
				Subscriptions: []client.Subscription{
					{ID: "evil-sub", URL: "https://example.com/\x1b[31mred\x1b[0m", LastError: "\x1b]0;pwn\x07boom", Enabled: true},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	var out bytes.Buffer
	// 9 (Proxy) -> s (SNI mode) -> random
	// u (IP Auto-Update) -> 6 (CF Custom IPs) -> 104.16.0.1, 172.64.0.1 -> b (back)
	// s (Subscriptions) -> b (back) -> q (quit)
	app := New(Options{
		In:          strings.NewReader("9\ns\nrandom\nu\n6\n104.16.0.1, 172.64.0.1\nb\ns\nb\nq\n"),
		Out:         &out,
		Client:      cli,
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app.Run(context.Background()); err != nil {
		t.Fatalf("TUI run failed: %v", err)
	}
	if gotSNIMode != "random" {
		t.Fatalf("expected proxySniMode=random patch, got %q", gotSNIMode)
	}
	if len(gotCFIPs) != 2 || gotCFIPs[0] != "104.16.0.1" || gotCFIPs[1] != "172.64.0.1" {
		t.Fatalf("expected cloudflareCustomIPs patch, got %v", gotCFIPs)
	}
	rendered := out.String()
	if !strings.Contains(rendered, "restart required") {
		t.Fatalf("expected restartRequired notice in TUI output:\n%s", rendered)
	}
	if strings.Contains(rendered, "\x1b[31m") || strings.Contains(rendered, "\x1b]0;") {
		t.Fatalf("expected ANSI escape sequences in subscription URL/error to be stripped from TUI output")
	}
}

func TestTUIRuleImportVerificationSubPreviewSigAndEOFReturn(t *testing.T) {
	var gotImport client.RuleImportRequest
	var gotSub client.Subscription
	sigValid := true

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 1,
				Info:          client.CoreInfo{Version: "1.2.0", OS: "linux", Arch: "amd64", Mode: "user"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "ip", Writable: true},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/rules":
			_ = json.NewEncoder(w).Encode(client.RulesResponse{Version: 1})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/rules/import":
			_ = json.NewDecoder(r.Body).Decode(&gotImport)
			_ = json.NewEncoder(w).Encode(client.RuleImportResponse{Version: 2, Imported: 2, Total: 2})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/subscriptions":
			_ = json.NewEncoder(w).Encode(client.SubscriptionsResponse{Version: 1})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/subscriptions":
			_ = json.NewDecoder(r.Body).Decode(&gotSub)
			_ = json.NewEncoder(w).Encode(client.SubscriptionsResponse{Version: 2})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/subscriptions/cloud-1/preview":
			_ = json.NewEncoder(w).Encode(client.SubscriptionPreviewResult{
				SubscriptionID: "cloud-1",
				SHA256:         "0123456789abcdef0123456789abcdef",
				SignatureValid: &sigValid,
				IncomingRules:  4,
				AddedIDs:       []string{"r1"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	var out bytes.Buffer
	// 1) Rules -> i (import URL + sha + pub + sig + overwrite=y) -> b
	// s) Subscriptions -> a (id, name, url, interval, auto, prefix, sha, pub, sig) -> p (preview cloud-1) -> b
	// u) IP Auto-Update -> 6 (CF custom IPs) -> immediate EOF (must exit cleanly without looping!)
	input := strings.Join([]string{
		"1", "i", "https://example.com/rules.yaml", "sha-abc", "pub-xyz", "sig-999", "y", "b",
		"s", "a", "cloud-1", "Cloud Pack", "https://example.com/sub.yaml", "3600", "y", "Cloud", "sub-sha", "sub-pub", "sub-sig",
		"p", "cloud-1", "b",
		"u", "6",
	}, "\n") + "\n"

	app := New(Options{
		In:          strings.NewReader(input),
		Out:         &out,
		Client:      cli,
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app.Run(context.Background()); err != nil {
		t.Fatalf("TUI run failed: %v", err)
	}
	if gotImport.URL != "https://example.com/rules.yaml" ||
		gotImport.ExpectedSHA256 != "sha-abc" ||
		gotImport.Ed25519PublicKey != "pub-xyz" ||
		gotImport.Signature != "sig-999" ||
		!gotImport.AllowOverwrite {
		t.Fatalf("unexpected TUI RuleImportRequest: %+v", gotImport)
	}
	if gotSub.ID != "cloud-1" || gotSub.ExpectedSHA256 != "sub-sha" || gotSub.Ed25519PublicKey != "sub-pub" || gotSub.Signature != "sub-sig" {
		t.Fatalf("unexpected TUI Subscription upsert: %+v", gotSub)
	}
	if !strings.Contains(out.String(), "sig=valid") {
		t.Fatalf("expected subscription preview output to include sig=valid:\n%s", out.String())
	}
}

func TestTUIRulesAllEditProxyStopLockMultiCDNAndTokenRedaction(t *testing.T) {
	var toggleAllCalls []bool
	var patchedRule client.RulePatch
	var proxyStopCalled bool
	var lastConfigPatch map[string]any

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 5,
				Info:          client.CoreInfo{Version: "1.2.0", OS: "linux", Arch: "amd64", Mode: "user"},
				Modes:         client.ModeStatus{HostsOptimize: true, SNIGuard: true, EffectiveMode: "combined"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "loopback", Writable: true},
				Proxy:         client.ProxyStatus{Running: true, Listen: "127.0.0.1:443", SNIMode: "auto"},
				Cloudflare: client.CloudflarePoolStatus{
					Enabled:   true,
					PoolSize:  20,
					CustomIPs: []string{"104.16.0.1"},
					Providers: []client.CDNProviderStatus{
						{ID: "cloudflare", Name: "Cloudflare", PoolSize: 20, CustomIPs: []string{"104.16.0.1"}},
						{ID: "fastly", Name: "Fastly", PoolSize: 12},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/rules":
			_ = json.NewEncoder(w).Encode(client.RulesResponse{
				Version: 1,
				Rules: []client.Rule{
					{ID: "my-rule", Name: "My Rule", Group: "Custom", Enabled: true, Domains: []string{"example.com"}},
				},
				Groups: []client.RuleGroup{{Name: "Custom", Total: 1, Enabled: 1}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/rules/group-toggle":
			var body struct {
				Group   string `json:"group"`
				Enabled bool   `json:"enabled"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Group == "*" {
				toggleAllCalls = append(toggleAllCalls, body.Enabled)
			}
			_ = json.NewEncoder(w).Encode(client.GroupToggleResponse{Version: 2, Changed: 1, Total: 1})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/rules/my-rule":
			_ = json.NewDecoder(r.Body).Decode(&patchedRule)
			_ = json.NewEncoder(w).Encode(client.RulesResponse{Version: 3})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/proxy/stop":
			proxyStopCalled = true
			_ = json.NewEncoder(w).Encode(client.ProxyStatus{Running: false})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			lastConfigPatch = nil
			_ = json.NewDecoder(r.Body).Decode(&lastConfigPatch)
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 6})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	var out bytes.Buffer

	// Scripted session:
	// 1 -> + (enable all) -> - (disable all) -> e (edit #1: keep name, group, domains; set staticIPs, note; set resolveDomains, forceCF, probeUrl, port) -> b
	// 9 (Proxy) -> 2 (Stop MUST be locked while SNI Guard ON + Proxy running)
	// u (IP Auto-Update) -> 7 (CDN provider fastly -> 151.101.1.69) -> b
	// w (WebUI) -> 1 (Start with ephemeral token) -> r (redraw dashboard - MUST redact #token=) -> w -> 3 (explicit reveal!) -> q
	input := strings.Join([]string{
		"1", "+", "-", "e", "1", "", "", "", "1.2.3.4, 5.6.7.8", "updated-note", "alt.example.com", "true", "https://example.com/probe", "8443", "b",
		"9", "2",
		"u", "7", "fastly", "151.101.1.69", "b",
		"w", "1",
		"r",
		"w", "3",
		"q",
	}, "\n") + "\n"

	authCfg := webui.Config{
		Listen:      "127.0.0.1:0",
		RequireAuth: true,
	}
	app := New(Options{
		In:          strings.NewReader(input),
		Out:         &out,
		Client:      cli,
		Lang:        i18n.EN,
		WebUIConfig: &authCfg,
	})
	if err := app.Run(context.Background()); err != nil {
		t.Fatalf("TUI session failed: %v", err)
	}

	if len(toggleAllCalls) != 2 || !toggleAllCalls[0] || toggleAllCalls[1] {
		t.Fatalf("expected Enable All (true) then Disable All (false), got %v", toggleAllCalls)
	}
	if patchedRule.StaticIPs == nil || len(*patchedRule.StaticIPs) != 2 || patchedRule.Note == nil || *patchedRule.Note != "updated-note" {
		t.Fatalf("expected rule edit patch with staticIPs and note, got %+v", patchedRule)
	}
	if patchedRule.ResolveDomains == nil || len(*patchedRule.ResolveDomains) != 1 || (*patchedRule.ResolveDomains)[0] != "alt.example.com" {
		t.Fatalf("expected resolveDomains=[alt.example.com], got %+v", patchedRule.ResolveDomains)
	}
	if patchedRule.ForceCloudflare == nil || !*patchedRule.ForceCloudflare {
		t.Fatalf("expected forceCloudflare=true, got %+v", patchedRule.ForceCloudflare)
	}
	if patchedRule.ProbeURL == nil || *patchedRule.ProbeURL != "https://example.com/probe" {
		t.Fatalf("expected probeUrl, got %+v", patchedRule.ProbeURL)
	}
	if patchedRule.Port == nil || *patchedRule.Port != 8443 {
		t.Fatalf("expected port=8443, got %+v", patchedRule.Port)
	}
	if proxyStopCalled {
		t.Fatalf("expected Proxy Stop to be locked when SNI Guard is enabled and Proxy is running")
	}
	cdnMap, _ := lastConfigPatch["cdnCustomIPs"].(map[string]any)
	if cdnMap == nil || cdnMap["fastly"] == nil || cdnMap["cloudflare"] == nil {
		t.Fatalf("expected multi-CDN patch preserving cloudflare and setting fastly, got %+v", lastConfigPatch)
	}

	rendered := out.String()
	if !strings.Contains(rendered, "CDN Edge Pools") || !strings.Contains(rendered, "Fastly") {
		t.Fatalf("expected multi-provider CDN overview in TUI output:\n%s", rendered)
	}
	if !strings.Contains(rendered, "[token hidden]") {
		t.Fatalf("expected dashboard redraws to redact ephemeral #token= URL:\n%s", rendered)
	}
	// Ephemeral #token= should appear exactly twice: once on initial Start and once on explicit w -> 3 reveal
	// (NOT on the dashboard redraws in between!).
	if count := strings.Count(rendered, "#token="); count != 2 {
		t.Fatalf("expected #token= to appear exactly twice (start + explicit reveal), got %d occurrences", count)
	}
}

func TestTUIManualHostsBunnyCDNRefreshAndSpeedTestSchedule(t *testing.T) {
	var gotHostsWrite client.HostsRawWriteRequest
	var gotRefreshProviders []string
	var gotBunnyPatch map[string]any
	var gotSpeedPatch map[string]any
	var speedStarted, speedStopped, speedRan bool

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 10,
				Info:          client.CoreInfo{Version: "1.3.0", OS: "linux", Arch: "amd64", Mode: "user"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "ip", Writable: true, EntryCount: 1},
				Cloudflare: client.CloudflarePoolStatus{
					Enabled: true, PoolSize: 20, Source: "https://www.cloudflare.com/ips-v4", Origin: "remote",
					Providers: []client.CDNProviderStatus{
						{ID: "cloudflare", Name: "Cloudflare", Source: "https://www.cloudflare.com/ips-v4", Origin: "remote", PoolSize: 20},
						{ID: "bunny", Name: "Bunny CDN", Source: "https://api.bunny.net/system/edgeserverlist", Origin: "remote", PoolSize: 64},
					},
				},
				SpeedTestSchedule: client.SpeedTestScheduleStatus{
					Running: false, Enabled: false, IntervalSec: 3600, ApplyOnSuccess: false,
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/hosts/raw":
			_ = json.NewEncoder(w).Encode(client.HostsRawDocument{
				Path: "/etc/hosts", Writable: true, Digest: "raw-digest-1", SizeBytes: 20, Content: "127.0.0.1 localhost\n",
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/hosts/raw":
			_ = json.NewDecoder(r.Body).Decode(&gotHostsWrite)
			_ = json.NewEncoder(w).Encode(client.ApplyOutcome{Action: "manual", Success: true, HostsCommitted: true, Flush: client.FlushResult{Status: "ok"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cloudflare/refresh":
			gotRefreshProviders = append(gotRefreshProviders, r.URL.Query().Get("provider"))
			_ = json.NewEncoder(w).Encode(client.CloudflarePoolStatus{
				Enabled: true, PoolSize: 20,
				Providers: []client.CDNProviderStatus{
					{ID: "cloudflare", Name: "Cloudflare", Origin: "remote", PoolSize: 20},
					{ID: "bunny", Name: "Bunny CDN", Origin: "remote", PoolSize: 64},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, ok := body["cdnCustomIPs"]; ok {
				gotBunnyPatch = body
			}
			if _, ok := body["speedTestSchedule"]; ok {
				gotSpeedPatch = body
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 11})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/speed-test/start":
			speedStarted = true
			_ = json.NewEncoder(w).Encode(client.SpeedTestScheduleStatus{Running: true, Enabled: true, IntervalSec: 1800})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/speed-test/stop":
			speedStopped = true
			_ = json.NewEncoder(w).Encode(client.SpeedTestScheduleStatus{Running: false, Enabled: true, IntervalSec: 1800})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/speed-test/run":
			speedRan = true
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(client.JobSnapshot{JobID: "tui-spd-1", Kind: "probe", Status: "running"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/jobs/tui-spd-1":
			_ = json.NewEncoder(w).Encode(client.JobSnapshot{
				JobID: "tui-spd-1", Kind: "probe", Status: "completed", Seq: 2,
				Report: []client.RuleProbeResult{
					{RuleID: "r1", RuleName: "Rule 1", Status: "ok", SpeedKBps: 600.0},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	var out bytes.Buffer

	// Scripted session:
	// h (Manual Hosts) -> 1 (view) -> 2 (add 104.16.0.9 example.test) -> b
	// u (IP Auto-Update & CDN) -> 5 (refresh all) -> 7 (bunny -> 185.152.64.1) -> 8 (bunny) -> b
	// 5 (Scheduler & Speed Test) -> 3 (true, 1800, true) -> 4 (start) -> 6 (run now) -> 5 (stop) -> b
	// q (quit)
	input := strings.Join([]string{
		"h", "1", "2", "104.16.0.9", "example.test", "b",
		"u", "5", "7", "bunny", "185.152.64.1", "8", "bunny", "b",
		"5", "3", "true", "1800", "true", "4", "6", "5", "b",
		"q",
	}, "\n") + "\n"

	app := New(Options{
		In:          strings.NewReader(input),
		Out:         &out,
		Client:      cli,
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app.Run(context.Background()); err != nil {
		t.Fatalf("TUI run failed: %v", err)
	}
	if gotHostsWrite.ExpectedDigest != "raw-digest-1" || !strings.Contains(gotHostsWrite.Content, "104.16.0.9 example.test") {
		t.Fatalf("unexpected manual hosts write: %+v", gotHostsWrite)
	}
	if len(gotRefreshProviders) != 2 || gotRefreshProviders[0] != "" || gotRefreshProviders[1] != "bunny" {
		t.Fatalf("expected CDN refresh calls ['', 'bunny'], got %v", gotRefreshProviders)
	}
	if cdnMap, _ := gotBunnyPatch["cdnCustomIPs"].(map[string]any); cdnMap == nil || cdnMap["bunny"] == nil {
		t.Fatalf("expected bunny custom IP patch, got %+v", gotBunnyPatch)
	}
	if stPatch, _ := gotSpeedPatch["speedTestSchedule"].(map[string]any); stPatch == nil || stPatch["enabled"] != true || stPatch["intervalSec"] != float64(1800) {
		t.Fatalf("expected speedTestSchedule patch, got %+v", gotSpeedPatch)
	}
	if !speedStarted || !speedStopped || !speedRan {
		t.Fatalf("expected speed test start/stop/run calls, got start=%v stop=%v run=%v", speedStarted, speedStopped, speedRan)
	}
	rendered := out.String()
	if !strings.Contains(rendered, "Bunny CDN") || !strings.Contains(rendered, "origin=remote") {
		t.Fatalf("expected Bunny CDN and origin=remote in TUI output:\n%s", rendered)
	}
	if !strings.Contains(rendered, "600.0 KB/s") {
		t.Fatalf("expected completed speed test avg/max in TUI output:\n%s", rendered)
	}
}

func TestTUIDetailedLogsMenuFilterConfigClearAndSanitization(t *testing.T) {
	var seenQueries []string
	var gotLevel string
	var gotFileEnabled *bool
	var cleared bool
	curLevel := "info"
	curFile := true

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 20,
				Info:          client.CoreInfo{Version: "1.4.0", OS: "linux", Arch: "amd64", Mode: "user"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "ip", Writable: true},
				Logging: client.LoggingStatus{
					Level:       curLevel,
					FileEnabled: curFile,
					FilePath:    "/var/log/networkhelper/core.log",
					FileSize:    3072,
					MaxFileMB:   10,
					MaxBackups:  3,
					RingCount:   2,
					RingCap:     2000,
					TotalLogged: 15,
					Components:  []string{"control", "proxy"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/logs":
			seenQueries = append(seenQueries, r.URL.RawQuery)
			_ = json.NewEncoder(w).Encode([]client.LogEntry{
				{
					Seq:       1,
					Timestamp: time.Date(2026, 12, 6, 10, 11, 12, 0, time.UTC),
					Level:     "warn",
					Component: "proxy",
					Message:   "sni retry \x1b[31mred\x1b[0m",
					Fields:    map[string]any{"port": float64(443), "domain": "cdn.example\x1b]0;evil\x07"},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if v, ok := body["logLevel"].(string); ok {
				gotLevel = v
				curLevel = v
			}
			if v, ok := body["logFileEnabled"].(bool); ok {
				b := v
				gotFileEnabled = &b
				curFile = v
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 21})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/logs":
			cleared = true
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	defer cli.Close()
	var out bytes.Buffer

	// l (Logs) -> 1 (filter: warn / proxy / sni) -> 2 (set level: debug) -> 3 (toggle file logging: OFF) -> 4 (clear logs) -> b -> q
	input := strings.Join([]string{
		"l",
		"1", "warn", "proxy", "sni",
		"2", "debug",
		"3",
		"4",
		"b",
		"q",
	}, "\n") + "\n"

	app := New(Options{
		In:          strings.NewReader(input),
		Out:         &out,
		Client:      cli,
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app.Run(context.Background()); err != nil {
		t.Fatalf("TUI session failed: %v", err)
	}

	if gotLevel != "debug" {
		t.Fatalf("expected logLevel=debug patch, got %q", gotLevel)
	}
	if gotFileEnabled == nil || *gotFileEnabled != false {
		t.Fatalf("expected logFileEnabled=false toggle patch, got %v", gotFileEnabled)
	}
	if !cleared {
		t.Fatalf("expected DELETE /api/v1/logs to be called")
	}
	foundFilteredQuery := false
	for _, q := range seenQueries {
		if strings.Contains(q, "level=warn") && strings.Contains(q, "component=proxy") && strings.Contains(q, "q=sni") {
			foundFilteredQuery = true
			break
		}
	}
	if !foundFilteredQuery {
		t.Fatalf("expected filtered LogsWithQuery call with level=warn&component=proxy&q=sni, got %v", seenQueries)
	}

	rendered := out.String()
	if strings.Contains(rendered, "\x1b") {
		t.Fatalf("expected ANSI escape sequences to be stripped from TUI logs output")
	}
	if !strings.Contains(rendered, "/var/log/networkhelper/core.log") || !strings.Contains(rendered, "3.0 KB") {
		t.Fatalf("expected file path and formatted size in TUI logs output:\n%s", rendered)
	}
	if !strings.Contains(rendered, "domain=cdn.example port=443") {
		t.Fatalf("expected sorted ANSI-sanitized structured fields in TUI logs output:\n%s", rendered)
	}
}

func TestTUIClearIPAutoUpdateFeedsAndShowLogsSnapshotGuard(t *testing.T) {
	// 1. Entering '-' for Custom feed URLs in IP Auto-Update menu MUST send `"customFeedUrls":[]`.
	var rawPatches []string
	mockCore1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 9,
				Info:          client.CoreInfo{Version: "1.4.2", OS: "linux", Arch: "amd64", Mode: "user"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "ip", Writable: true},
				IPAutoUpdate: client.IPAutoUpdateStatus{
					Enabled:               true,
					IntervalSec:           3600,
					AttemptsPerInterval:   3,
					RetryBackoffSec:       30,
					RefreshCloudflarePool: true,
					CustomFeedURLs:        []string{"https://example.com/feed.txt"},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			var buf bytes.Buffer
			_, _ = buf.ReadFrom(r.Body)
			rawPatches = append(rawPatches, buf.String())
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 10})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore1.Close()

	var out1 bytes.Buffer
	// u (IP Auto-Update) -> 1 (Configure) -> keep enabled/interval/attempts/backoff/refreshCF/probe/apply -> "-" (clear feeds) -> b -> q
	input1 := strings.Join([]string{"u", "1", "", "", "", "", "", "", "", "-", "b", "q"}, "\n") + "\n"
	app1 := New(Options{
		In:          strings.NewReader(input1),
		Out:         &out1,
		Client:      client.New(client.Config{HTTPURL: mockCore1.URL}),
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app1.Run(context.Background()); err != nil {
		t.Fatalf("TUI session 1 failed: %v", err)
	}
	if len(rawPatches) != 1 || !strings.Contains(rawPatches[0], `"customFeedUrls":[]`) {
		t.Fatalf("expected TUI '-' clear feeds to send \"customFeedUrls\":[], got %v", rawPatches)
	}

	// 2. When Snapshot fails in showLogs, option 3 MUST NOT blindly toggle FileEnabled=true.
	var snapFailPatchCalled bool
	mockCoreFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"UNAVAILABLE","message":"snapshot unavailable"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/logs":
			_ = json.NewEncoder(w).Encode([]client.LogEntry{{Seq: 1, Level: "info", Component: "core", Message: "ok"}})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			snapFailPatchCalled = true
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 2})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCoreFail.Close()

	var out2 bytes.Buffer
	app2 := New(Options{
		In:          strings.NewReader("l\n3\nb\nq\n"),
		Out:         &out2,
		Client:      client.New(client.Config{HTTPURL: mockCoreFail.URL}),
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app2.Run(context.Background()); err != nil {
		t.Fatalf("TUI session 2 failed: %v", err)
	}
	if snapFailPatchCalled {
		t.Fatalf("expected showLogs option 3 NOT to PATCH config when Snapshot fails")
	}
	if !strings.Contains(out2.String(), "snapshot unavailable") {
		t.Fatalf("expected snapshot error to be surfaced via printOpFailed, got:\n%s", out2.String())
	}

	// 3. When initial Snapshot fails once in showLogs but retry inside option 3 succeeds with FileEnabled=true,
	//    option 3 MUST toggle to logFileEnabled=false (NOT guess false -> true).
	snapCalls := 0
	var retryPatch map[string]any
	mockCoreRetry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			snapCalls++
			// Call #1 is dashboard banner; Call #2 is showLogs initial snapshot (fail it!); Call #3+ succeed with FileEnabled=true.
			if snapCalls == 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":{"code":"TEMP","message":"transient snapshot fail"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 14,
				Info:          client.CoreInfo{Version: "1.4.2", OS: "linux", Arch: "amd64", Mode: "user"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "ip", Writable: true},
				Logging:       client.LoggingStatus{Level: "info", FileEnabled: true},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/logs":
			_ = json.NewEncoder(w).Encode([]client.LogEntry{{Seq: 1, Level: "info", Component: "core", Message: "ok"}})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			_ = json.NewDecoder(r.Body).Decode(&retryPatch)
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 15})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCoreRetry.Close()

	var out3 bytes.Buffer
	app3 := New(Options{
		In:          strings.NewReader("l\n3\nb\nq\n"),
		Out:         &out3,
		Client:      client.New(client.Config{HTTPURL: mockCoreRetry.URL}),
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app3.Run(context.Background()); err != nil {
		t.Fatalf("TUI session 3 failed: %v", err)
	}
	if retryPatch == nil || retryPatch["logFileEnabled"] != false || retryPatch["expectedVersion"] != float64(14) {
		t.Fatalf("expected option 3 retry snapshot to patch logFileEnabled=false expectedVersion=14, got %+v", retryPatch)
	}
}

func TestTUIIntervalBoundsBackoffZeroAndStrictHostname(t *testing.T) {
	var rawPatches []string
	var hostsWrites int
	var subPosts int

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 22,
				Info:          client.CoreInfo{Version: "1.4.3", OS: "linux", Arch: "amd64", Mode: "user"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "ip", Writable: true},
				IPAutoUpdate:  client.IPAutoUpdateStatus{Enabled: true, IntervalSec: 3600, AttemptsPerInterval: 3, RetryBackoffSec: 30},
				SpeedTestSchedule: client.SpeedTestScheduleStatus{
					Enabled: false, IntervalSec: 3600,
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			var buf bytes.Buffer
			_, _ = buf.ReadFrom(r.Body)
			rawPatches = append(rawPatches, buf.String())
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 23})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/hosts/raw":
			_ = json.NewEncoder(w).Encode(client.HostsRawDocument{Path: "/etc/hosts", Writable: true, Digest: "d1", Content: "127.0.0.1 localhost\n"})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/hosts/raw":
			hostsWrites++
			_ = json.NewEncoder(w).Encode(client.ApplyOutcome{Success: true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/subscriptions":
			_ = json.NewEncoder(w).Encode(client.SubscriptionsResponse{Version: 1})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/subscriptions":
			subPosts++
			_ = json.NewEncoder(w).Encode(client.SubscriptionsResponse{Version: 2})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	// 1. u -> 1: valid retryBackoffSec=0 MUST succeed; out-of-range interval=59 rejected.
	// 2. 5 -> 3: out-of-range speed-test interval=59 rejected.
	// 3. s -> a: out-of-range subscription interval=59 rejected.
	// 4. h -> 2: invalid hostname "bad..example.com" rejected.
	input := strings.Join([]string{
		"u",
		"1", "", "3600", "3", "0", "false", "", "", "",
		"1", "", "59", "3", "0", "", "", "", "",
		"b",
		"5",
		"3", "true", "59", "false",
		"b",
		"s",
		"a", "s1", "Sub", "https://example.com/r.yaml", "59", "y", "", "", "", "",
		"b",
		"h",
		"2", "104.16.0.1", "bad..example.com",
		"b",
		"q",
	}, "\n") + "\n"

	var out bytes.Buffer
	app := New(Options{
		In:          strings.NewReader(input),
		Out:         &out,
		Client:      client.New(client.Config{HTTPURL: mockCore.URL}),
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app.Run(context.Background()); err != nil {
		t.Fatalf("TUI run failed: %v", err)
	}
	if len(rawPatches) != 1 || !strings.Contains(rawPatches[0], `"retryBackoffSec":0`) || !strings.Contains(rawPatches[0], `"refreshCloudflarePool":false`) {
		t.Fatalf("expected exactly 1 valid PATCH with retryBackoffSec:0 and refreshCloudflarePool:false, got %v", rawPatches)
	}
	if hostsWrites != 0 {
		t.Fatalf("expected invalid hostname bad..example.com to be rejected before PUT, got %d writes", hostsWrites)
	}
	if subPosts != 0 {
		t.Fatalf("expected invalid subscription interval 59 to be rejected before POST, got %d posts", subPosts)
	}
}

func TestPass9TUIPersistedSNIModeAndPlatformGatedRedirectMenu(t *testing.T) {
	redirectSupported := false
	var redirectCalls int

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				Info:          client.CoreInfo{Version: "1.4.3", OS: "windows", Arch: "amd64", Mode: "user"},
				ConfigVersion: 5,
				Config:        map[string]any{"proxy": map[string]any{"sniMode": "auto"}},
				Proxy:         client.ProxyStatus{Running: true, Listen: "127.0.0.1:443", SNIMode: "none", RestartRequired: true},
				Redirect:      client.RedirectStatus{Supported: redirectSupported, Needed: redirectSupported, Installed: false, LoopbackIP: "127.0.0.1", TargetPort: 8443},
			})
		case r.Method == http.MethodPost && (r.URL.Path == "/api/v1/redirect/install" || r.URL.Path == "/api/v1/redirect/remove"):
			redirectCalls++
			_ = json.NewEncoder(w).Encode(client.RedirectStatus{Supported: true, Installed: true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	// 1. When Redirect.Supported == false: menuProxyAndCA hides options 7 & 8, refuses 7 cleanly, and displays persisted+active SNI mode.
	var out1 bytes.Buffer
	app1 := New(Options{
		In:          strings.NewReader("9\n7\nq\n"),
		Out:         &out1,
		Client:      client.New(client.Config{HTTPURL: mockCore.URL}),
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app1.Run(context.Background()); err != nil {
		t.Fatalf("TUI unsupported-redirect session failed: %v", err)
	}
	s1 := out1.String()
	if !strings.Contains(s1, "SNI=auto (active: none)") {
		t.Fatalf("expected persisted+active SNI mode in TUI output, got:\n%s", s1)
	}
	if strings.Contains(s1, "7) Install Linux 443 Redirect") {
		t.Fatalf("expected Linux 443 Redirect menu items to be hidden when Redirect.Supported=false, got:\n%s", s1)
	}
	if !strings.Contains(s1, "not supported on this platform") || redirectCalls != 0 {
		t.Fatalf("expected option 7 to be blocked cleanly without calling Core (calls=%d), got:\n%s", redirectCalls, s1)
	}

	// 2. When Redirect.Supported == true: menuProxyAndCA displays Redirect status & options 7/8 and allows option 7.
	redirectSupported = true
	var out2 bytes.Buffer
	app2 := New(Options{
		In:          strings.NewReader("9\n7\nq\n"),
		Out:         &out2,
		Client:      client.New(client.Config{HTTPURL: mockCore.URL}),
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app2.Run(context.Background()); err != nil {
		t.Fatalf("TUI supported-redirect session failed: %v", err)
	}
	s2 := out2.String()
	if !strings.Contains(s2, "7) Install Linux 443 Redirect") || !strings.Contains(s2, "127.0.0.1:8443") || redirectCalls != 1 {
		t.Fatalf("expected Linux 443 Redirect status & action when Supported=true (calls=%d), got:\n%s", redirectCalls, s2)
	}
}

func TestTUIApplyOutcomeFailureAndPartialStatus(t *testing.T) {
	var out bytes.Buffer
	app := New(Options{Out: &out, Lang: i18n.EN})

	// 1. Uncommitted failure prints error details and suppresses the success line.
	app.printApplyOutcome(client.ApplyOutcome{
		HostsCommitted: false,
		Success:        false,
		Warnings:       []string{"write blocked"},
		Flush:          client.FlushResult{Status: "failed", Error: "dns down"},
		StateError:     "state skipped",
	}, "SHOULD NOT APPEAR")
	sFail := out.String()
	if strings.Contains(sFail, "SHOULD NOT APPEAR") {
		t.Fatalf("expected uncommitted failure not to print success line, got:\n%s", sFail)
	}
	for _, want := range []string{"hosts not committed", "write blocked", "dns down", "state skipped"} {
		if !strings.Contains(sFail, want) {
			t.Fatalf("expected %q in uncommitted failure output, got:\n%s", want, sFail)
		}
	}

	// 2. Partial failure prints committed line plus WARNING with details.
	out.Reset()
	app.printApplyOutcome(client.ApplyOutcome{
		HostsCommitted: true,
		PartialSuccess: true,
		Success:        false,
		Warnings:       []string{"partial notice"},
		Flush:          client.FlushResult{Status: "failed", Error: "flush err"},
		StateError:     "state read-only",
	}, "Restored hosts cleanly (DNS flush=failed)")
	sPart := out.String()
	for _, want := range []string{"Restored hosts cleanly", "WARNING", "partial notice", "flush err", "state read-only"} {
		if !strings.Contains(sPart, want) {
			t.Fatalf("expected %q in partial failure output, got:\n%s", want, sPart)
		}
	}
}
