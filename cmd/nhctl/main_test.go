package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/updater"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

func TestParseCLIArgsGlobalBeforeAndAfterSubcommand(t *testing.T) {
	// Post-subcommand --webui-auth MUST NOT be silently ignored!
	p1, err := parseCLIArgs([]string{"webui", "--webui-listen", "127.0.0.1:35990", "--webui-auth"})
	if err != nil {
		t.Fatalf("parseCLIArgs failed: %v", err)
	}
	if p1.cmd != "webui" || len(p1.subArgs) != 0 {
		t.Fatalf("unexpected cmd/subArgs: cmd=%q subArgs=%v", p1.cmd, p1.subArgs)
	}
	if !p1.seen["webui-auth"] || !p1.g.webuiAuth {
		t.Fatalf("expected post-subcommand --webui-auth to enable webuiAuth, got seen=%v val=%v", p1.seen["webui-auth"], p1.g.webuiAuth)
	}
	if p1.g.webuiListen != "127.0.0.1:35990" {
		t.Fatalf("unexpected webuiListen: %q", p1.g.webuiListen)
	}

	// Post-subcommand --json and --data-dir work cleanly.
	p2, err := parseCLIArgs([]string{"status", "--json", "--data-dir", "/tmp/nh-test"})
	if err != nil {
		t.Fatalf("parseCLIArgs status failed: %v", err)
	}
	if p2.cmd != "status" || !p2.g.asJSON || p2.g.dataDir != "/tmp/nh-test" || len(p2.subArgs) != 0 {
		t.Fatalf("unexpected parsed status args: %+v", p2)
	}

	// Subcommand-specific flags stay in subArgs while global flags are extracted.
	p3, err := parseCLIArgs([]string{"sub", "sync", "--force", "--data-dir", "/tmp/nh-sub", "pack1", "--json"})
	if err != nil {
		t.Fatalf("parseCLIArgs sub sync failed: %v", err)
	}
	if p3.cmd != "sub" || !p3.g.asJSON || p3.g.dataDir != "/tmp/nh-sub" {
		t.Fatalf("unexpected global flags for sub sync: %+v", p3)
	}
	if len(p3.subArgs) != 3 || p3.subArgs[0] != "sync" || p3.subArgs[1] != "--force" || p3.subArgs[2] != "pack1" {
		t.Fatalf("unexpected subArgs for sub sync: %v", p3.subArgs)
	}

	// Unknown global flag before subcommand returns error.
	if _, err := parseCLIArgs([]string{"--definitely-unknown"}); err == nil {
		t.Fatalf("expected unknown global flag to fail")
	}

	// Unknown flag after webui lands in subArgs and exits 2.
	if code := run([]string{"webui", "--bogus"}); code != 2 {
		t.Fatalf("expected exit 2 for `webui --bogus`, got %d", code)
	}
}

func TestHelpAndVersionExitZero(t *testing.T) {
	for _, args := range [][]string{
		{"--help"},
		{"-h"},
		{"help"},
		{"--version"},
		{"-v"},
		{"version"},
	} {
		if code := run(args); code != 0 {
			t.Fatalf("expected exit 0 for %v, got %d", args, code)
		}
	}
}

func TestReadSecretFromFileOrEnvValidation(t *testing.T) {
	dir := t.TempDir()
	emptyPath := filepath.Join(dir, "empty.secret")
	if err := os.WriteFile(emptyPath, []byte("   \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSecretFromFileOrEnv(emptyPath, "UNUSED_ENV"); err == nil {
		t.Fatalf("expected empty explicit secret file to fail")
	}

	validPath := filepath.Join(dir, "ok.secret")
	if err := os.WriteFile(validPath, []byte("  super-secret-value-12345  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setCLITestFilePrivate(t, validPath)
	got, err := readSecretFromFileOrEnv(validPath, "UNUSED_ENV")
	if err != nil || got != "super-secret-value-12345" {
		t.Fatalf("expected trimmed secret, got %q err=%v", got, err)
	}
}

func TestParseBoolStrict(t *testing.T) {
	if v, err := parseBoolStrict("x", "true"); err != nil || !v {
		t.Fatalf("expected true, got %v err=%v", v, err)
	}
	if v, err := parseBoolStrict("x", "false"); err != nil || v {
		t.Fatalf("expected false, got %v err=%v", v, err)
	}
	if _, err := parseBoolStrict("x", "tru"); err == nil {
		t.Fatalf("expected typo 'tru' to fail strict bool parsing")
	}
}

func TestV12CLIFailClosedAndFlagHardening(t *testing.T) {
	// 1. Corrupt webui.json MUST fail closed (exit 2) on `nhctl webui`.
	dir := t.TempDir()
	corruptPath := filepath.Join(dir, "webui.json")
	if err := os.WriteFile(corruptPath, []byte(`{"require_auth": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	setCLITestFilePrivate(t, corruptPath)
	if code := run([]string{"webui", "--data-dir", dir}); code != 2 {
		t.Fatalf("expected exit 2 on corrupt webui.json, got %d", code)
	}

	// 2. --webui-token-file when requireAuth=false (via webui.json or --webui-auth=false) must fail closed (exit 2).
	tokDir := t.TempDir()
	tokPath := filepath.Join(tokDir, "webui.token")
	if err := os.WriteFile(tokPath, []byte("strong-webui-token-123456\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setCLITestFilePrivate(t, tokPath)
	if err := webui.SaveConfig(filepath.Join(tokDir, "webui.json"), webui.Config{
		Listen:      webui.DefaultListen,
		RequireAuth: false,
	}); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"webui", "--data-dir", tokDir, "--webui-token-file", tokPath}); code != 2 {
		t.Fatalf("expected exit 2 when --webui-token-file is passed while webui.json has requireAuth=false, got %d", code)
	}
	if code := run([]string{"webui", "--data-dir", tokDir, "--webui-token-file", tokPath, "--webui-auth=false"}); code != 2 {
		t.Fatalf("expected exit 2 when --webui-token-file conflicts with --webui-auth=false, got %d", code)
	}

	// 3. Reject triple-dash flags, --help=false, and missing flag value swallowed by next global flag.
	for _, badArgs := range [][]string{
		{"---help"},
		{"--help=false"},
		{"--version=false"},
		{"webui", "--data-dir", "--webui-auth"},
	} {
		if _, err := parseCLIArgs(badArgs); err == nil {
			t.Errorf("expected parseCLIArgs(%v) to fail", badArgs)
		}
	}

	// 4. Preserve `--` separator for subcommands and reorder interspersed bool flags.
	p, err := parseCLIArgs([]string{"test", "--", "-rule-id"})
	if err != nil {
		t.Fatalf("parseCLIArgs test -- failed: %v", err)
	}
	ids, err := parsePositionalRuleIDs("probe", p.subArgs)
	if err != nil || len(ids) != 1 || ids[0] != "-rule-id" {
		t.Fatalf("expected -rule-id after --, got ids=%v err=%v", ids, err)
	}

	reordered := reorderBoolFlagsFirst([]string{"pack1", "--force"}, map[string]bool{"force": true})
	if len(reordered) != 2 || reordered[0] != "--force" || reordered[1] != "pack1" {
		t.Fatalf("unexpected reordered flags: %v", reordered)
	}

	// 5. Negative audit limit exits 2.
	if code := run([]string{"audit", "--limit", "-5"}); code != 2 {
		t.Fatalf("expected exit 2 for audit --limit -5, got %d", code)
	}

	// 6. Multiline secret file rejected.
	multiPath := filepath.Join(tokDir, "multi.secret")
	if err := os.WriteFile(multiPath, []byte("line1\nline2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSecretFromFileOrEnv(multiPath, "UNUSED_ENV"); err == nil {
		t.Fatalf("expected multiline secret file to be rejected")
	}
}

func TestScopedSubcommandFlagsApplyAndJSON(t *testing.T) {
	// `nhctl sub sync-all --apply --json` MUST NOT swallow --json as value of boolean --apply!
	p1, err := parseCLIArgs([]string{"sub", "sync-all", "--apply", "--json"})
	if err != nil {
		t.Fatalf("parseCLIArgs sub sync-all --apply --json failed: %v", err)
	}
	if p1.cmd != "sub" || !p1.g.asJSON {
		t.Fatalf("expected cmd=sub and asJSON=true, got cmd=%q asJSON=%v", p1.cmd, p1.g.asJSON)
	}
	if len(p1.subArgs) != 2 || p1.subArgs[0] != "sync-all" || p1.subArgs[1] != "--apply" {
		t.Fatalf("unexpected subArgs: %v", p1.subArgs)
	}

	// `nhctl sub add --enabled --json --id a --url https://example.com/r.yaml` keeps --json global!
	p2, err := parseCLIArgs([]string{"sub", "add", "--enabled", "--json", "--id", "a", "--url", "https://example.com/r.yaml"})
	if err != nil {
		t.Fatalf("parseCLIArgs sub add failed: %v", err)
	}
	if !p2.g.asJSON {
		t.Fatalf("expected --json to be parsed globally after boolean --enabled on sub add")
	}

	// Standardized boolean flags work cleanly as bare `--apply` or `--apply=true`/`--apply=false` alongside `--json`.
	p3, err := parseCLIArgs([]string{"ip-update", "config", "--apply", "--json"})
	if err != nil {
		t.Fatalf("parseCLIArgs ip-update config --apply --json failed: %v", err)
	}
	if !p3.g.asJSON || len(p3.subArgs) != 2 || p3.subArgs[1] != "--apply" {
		t.Fatalf("unexpected ip-update config parse result: asJSON=%v subArgs=%v", p3.g.asJSON, p3.subArgs)
	}
	p4, err := parseCLIArgs([]string{"ip-update", "config", "--apply=false", "--json"})
	if err != nil {
		t.Fatalf("parseCLIArgs ip-update config --apply=false --json failed: %v", err)
	}
	if !p4.g.asJSON || len(p4.subArgs) != 2 || p4.subArgs[1] != "--apply=false" {
		t.Fatalf("unexpected ip-update config =false parse result: asJSON=%v subArgs=%v", p4.g.asJSON, p4.subArgs)
	}
}

func TestWebUITokenEnvDoesNotBreakNonWebUICommands(t *testing.T) {
	t.Setenv("NETWORKHELPER_WEBUI_TOKEN", "my-env-webui-token-123456")

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				Info: client.CoreInfo{Version: "1.2.0", OS: "windows", Arch: "amd64", Mode: "user", ProtocolVersion: "1.0"},
			})
		case "/api/v1/doctor":
			_ = json.NewEncoder(w).Encode(client.DoctorReport{Problems: 0, Warnings: 0})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	// Non-WebUI commands MUST succeed even when NETWORKHELPER_WEBUI_TOKEN is set without --webui-auth.
	if code := run([]string{"status", "--core-url", mockCore.URL, "--json"}); code != 0 {
		t.Fatalf("expected `nhctl status` to exit 0 with NETWORKHELPER_WEBUI_TOKEN set, got %d", code)
	}
	if code := run([]string{"doctor", "--core-url", mockCore.URL, "--json"}); code != 0 {
		t.Fatalf("expected `nhctl doctor` to exit 0 with NETWORKHELPER_WEBUI_TOKEN set, got %d", code)
	}

	// Meanwhile `nhctl webui` with requireAuth=false (persisted or --webui-auth=false) MUST fail closed (exit 2) when NETWORKHELPER_WEBUI_TOKEN is set.
	noAuthDir := t.TempDir()
	if err := webui.SaveConfig(filepath.Join(noAuthDir, "webui.json"), webui.Config{
		Listen:      webui.DefaultListen,
		RequireAuth: false,
	}); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"webui", "--data-dir", noAuthDir}); code != 2 {
		t.Fatalf("expected `nhctl webui` to exit 2 when NETWORKHELPER_WEBUI_TOKEN is set and webui.json has requireAuth=false, got %d", code)
	}
	if code := run([]string{"webui", "--data-dir", t.TempDir(), "--webui-auth=false"}); code != 2 {
		t.Fatalf("expected `nhctl webui --webui-auth=false` to exit 2 when NETWORKHELPER_WEBUI_TOKEN is set, got %d", code)
	}
}

func TestExplicitCoreURLValidationInCLI(t *testing.T) {
	// Cleartext non-loopback http:// rejected (exit 2).
	if code := run([]string{"status", "--core-url", "http://192.168.1.50:35566"}); code != 2 {
		t.Fatalf("expected exit 2 for cleartext non-loopback --core-url, got %d", code)
	}
	// Embedded userinfo rejected (exit 2).
	if code := run([]string{"status", "--core-url", "https://user:pass@core.example:35566"}); code != 2 {
		t.Fatalf("expected exit 2 for --core-url with userinfo, got %d", code)
	}
	// Path prefix rejected (exit 2).
	if code := run([]string{"status", "--core-url", "https://core.example:35566/prefix"}); code != 2 {
		t.Fatalf("expected exit 2 for --core-url with path prefix, got %d", code)
	}
}

func TestPriorityCLISubcommandsEndToEnd(t *testing.T) {
	var gotSNIMode string
	var gotCFIPs []string
	var syncedApply bool

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 5,
				Info:          client.CoreInfo{Version: "1.2.0", OS: "windows", Arch: "amd64", Mode: "user", ProtocolVersion: "1.0"},
				Proxy:         client.ProxyStatus{Running: true, Listen: "127.0.0.1:443", SNIMode: gotSNIMode, RestartRequired: gotSNIMode != ""},
				Cloudflare:    client.CloudflarePoolStatus{Enabled: true, PoolSize: 4, CustomIPs: gotCFIPs},
				Scheduler:     client.SchedulerStatus{Running: true, RefreshIntervalSec: 3600, HealthCheckSec: 300},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if v, ok := body["proxySniMode"].(string); ok {
				gotSNIMode = v
			}
			if arr, ok := body["cloudflareCustomIPs"].([]any); ok {
				gotCFIPs = nil
				for _, x := range arr {
					if s, ok := x.(string); ok {
						gotCFIPs = append(gotCFIPs, s)
					}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 6})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/rules":
			_ = json.NewEncoder(w).Encode(client.RulesResponse{
				Version: 1,
				Rules:   []client.Rule{{ID: "r1", Name: "R1", Group: "Custom", Enabled: true, Domains: []string{"example.com"}}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/subscriptions/sync-all":
			var body client.SubscriptionSyncRequest
			_ = json.NewDecoder(r.Body).Decode(&body)
			syncedApply = body.Apply
			_ = json.NewEncoder(w).Encode([]client.SubscriptionSyncResult{{SubscriptionID: "s1", Changed: true, Applied: body.Apply}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/scheduler/start":
			_ = json.NewEncoder(w).Encode(client.SchedulerStatus{Running: true, RefreshIntervalSec: 1800, HealthCheckSec: 120})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/jobs/health":
			_ = json.NewEncoder(w).Encode(client.JobSnapshot{JobID: "h-1", Kind: "health", Status: "running"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/jobs/h-1":
			_ = json.NewEncoder(w).Encode(client.JobSnapshot{
				JobID: "h-1", Kind: "health", Status: "completed", Seq: 2,
				Report: client.HealthReport{Total: 1, Healthy: 1, Unhealthy: 0, Items: []client.HealthCheckItem{{Domain: "example.com", IP: "1.2.3.4", Healthy: true, LatencyMs: 12.5}}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/logs":
			_ = json.NewEncoder(w).Encode([]client.LogEntry{{Timestamp: time.Now(), Level: "info", Component: "core", Message: "ready"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/support-bundle":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.2.0", "redacted": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	for _, args := range [][]string{
		{"sub", "sync-all", "--apply", "--json", "--core-url", mockCore.URL},
		{"rules", "list", "--core-url", mockCore.URL},
		{"proxy", "sni-mode", "empty", "--core-url", mockCore.URL},
		{"cf", "custom-ips", "set", "104.16.0.1,172.64.0.1", "--core-url", mockCore.URL},
		{"scheduler", "start", "--refresh", "1800", "--health", "120", "--core-url", mockCore.URL},
		{"health", "--core-url", mockCore.URL},
		{"logs", "--level", "info", "--limit", "10", "--core-url", mockCore.URL},
		{"support-bundle", "--core-url", mockCore.URL},
	} {
		if code := run(args); code != 0 {
			t.Fatalf("command %v exited %d, want 0", args, code)
		}
	}
	if !syncedApply {
		t.Fatalf("expected `sub sync-all --apply --json` to pass apply=true")
	}
	if gotSNIMode != "empty" {
		t.Fatalf("expected proxySniMode=empty, got %q", gotSNIMode)
	}
	if len(gotCFIPs) != 2 || !strings.EqualFold(gotCFIPs[0], "104.16.0.1") {
		t.Fatalf("expected cloudflareCustomIPs updated, got %v", gotCFIPs)
	}
}

func TestCLIRulesImportVerificationFlags(t *testing.T) {
	var got client.RuleImportRequest
	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/rules/import" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":3,"imported":1,"total":5}`))
	}))
	defer mockCore.Close()

	packPath := filepath.Join(t.TempDir(), "pack.yaml")
	if err := os.WriteFile(packPath, []byte("rules: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	code := run([]string{
		"rules", "import",
		"--file", packPath,
		"--sha256", "abcdef012345",
		"--ed25519-pubkey", "pub-123",
		"--signature", "sig-456",
		"--allow-overwrite",
		"--json",
		"--core-url", mockCore.URL,
	})
	if code != 0 {
		t.Fatalf("expected rules import to exit 0, got %d", code)
	}
	if got.Content != "rules: []\n" ||
		got.ExpectedSHA256 != "abcdef012345" ||
		got.Ed25519PublicKey != "pub-123" ||
		got.Signature != "sig-456" ||
		!got.AllowOverwrite {
		t.Fatalf("unexpected RuleImportRequest sent by CLI: %+v", got)
	}
}

func TestCLITimeoutFlagMultiProviderCDNAndRulesGroupAll(t *testing.T) {
	// 1. --timeout parsing and validation.
	p, err := parseCLIArgs([]string{"status", "--timeout", "45s", "--json"})
	if err != nil {
		t.Fatalf("parseCLIArgs --timeout failed: %v", err)
	}
	if p.g.timeout != 45*time.Second || !p.g.asJSON {
		t.Fatalf("unexpected parsed timeout/json: %+v", p.g)
	}
	if code := run([]string{"status", "--timeout", "0s"}); code != 2 {
		t.Fatalf("expected exit 2 for --timeout 0s, got %d", code)
	}

	// 2. Multi-provider CDN custom IPs (`--provider fastly` vs default `cloudflare`) + `rules group * on`.
	var lastPatch map[string]any
	var lastGroup string
	var lastEnabled bool
	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 7,
				Cloudflare: client.CloudflarePoolStatus{
					Enabled:   true,
					PoolSize:  20,
					Source:    "remote",
					Origin:    "cache",
					CustomIPs: []string{"104.16.0.1"},
					Providers: []client.CDNProviderStatus{
						{ID: "cloudflare", Name: "Cloudflare", PoolSize: 20, CustomIPs: []string{"104.16.0.1"}},
						{ID: "fastly", Name: "Fastly", PoolSize: 12},
					},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			lastPatch = nil
			_ = json.NewDecoder(r.Body).Decode(&lastPatch)
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 8})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/rules/group-toggle":
			var body struct {
				Group   string `json:"group"`
				Enabled bool   `json:"enabled"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastGroup = body.Group
			lastEnabled = body.Enabled
			_ = json.NewEncoder(w).Encode(client.GroupToggleResponse{Version: 2, Changed: 5, Total: 5})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	// cf status displays multi-provider pools without error.
	if code := run([]string{"cf", "status", "--core-url", mockCore.URL}); code != 0 {
		t.Fatalf("cf status exited %d", code)
	}

	// cf custom --provider fastly set preserves cloudflare IPs and updates cdnCustomIPs["fastly"].
	if code := run([]string{"cf", "custom", "--provider", "fastly", "set", "151.101.1.69,199.232.69.194", "--core-url", mockCore.URL, "--json"}); code != 0 {
		t.Fatalf("cf custom --provider fastly set exited %d", code)
	}
	cdnMap, _ := lastPatch["cdnCustomIPs"].(map[string]any)
	if cdnMap == nil || cdnMap["fastly"] == nil || cdnMap["cloudflare"] == nil {
		t.Fatalf("expected cdnCustomIPs to preserve cloudflare and set fastly, got %+v", lastPatch)
	}
	if _, hasCF := lastPatch["cloudflareCustomIPs"]; hasCF {
		t.Fatalf("did not expect cloudflareCustomIPs when updating fastly provider: %+v", lastPatch)
	}

	// cf custom --provider cloudflare set sends BOTH cdnCustomIPs and cloudflareCustomIPs.
	if code := run([]string{"cf", "custom", "--provider", "cloudflare", "set", "104.16.0.9", "--core-url", mockCore.URL}); code != 0 {
		t.Fatalf("cf custom --provider cloudflare set exited %d", code)
	}
	if _, hasCF := lastPatch["cloudflareCustomIPs"]; !hasCF {
		t.Fatalf("expected cloudflareCustomIPs when updating cloudflare provider: %+v", lastPatch)
	}

	// Invalid provider rejected with exit 2.
	if code := run([]string{"cf", "custom", "--provider", "bogus", "list", "--core-url", mockCore.URL}); code != 2 {
		t.Fatalf("expected exit 2 for invalid CDN provider, got %d", code)
	}

	// rules group * on works atomically.
	if code := run([]string{"rules", "group", "*", "on", "--core-url", mockCore.URL}); code != 0 {
		t.Fatalf("rules group * on exited %d", code)
	}
	if lastGroup != "*" || !lastEnabled {
		t.Fatalf("expected group=* enabled=true, got group=%q enabled=%v", lastGroup, lastEnabled)
	}
}

func TestCLIHostsRawBunnyCDNRefreshAndSpeedTest(t *testing.T) {
	// 1. Flag scoping for new commands with trailing --json.
	for _, tc := range []struct {
		args    []string
		wantCmd string
	}{
		{[]string{"hosts", "set-raw", "--file", "hosts.txt", "--json"}, "hosts"},
		{[]string{"cf", "refresh", "--provider", "bunny", "--json"}, "cf"},
		{[]string{"speed-test", "set", "--enabled", "--interval", "1800", "--apply=false", "--json"}, "speed-test"},
		{[]string{"resolvers", "bench", "--domain", "example.com", "--json"}, "resolvers"},
		{[]string{"redirect", "status", "--json"}, "redirect"},
	} {
		p, err := parseCLIArgs(tc.args)
		if err != nil {
			t.Fatalf("parseCLIArgs(%v) failed: %v", tc.args, err)
		}
		if p.cmd != tc.wantCmd || !p.g.asJSON {
			t.Fatalf("parseCLIArgs(%v) got cmd=%q asJSON=%v", tc.args, p.cmd, p.g.asJSON)
		}
	}

	var gotHostsWrites []client.HostsRawWriteRequest
	var gotRefreshProviders []string
	var lastConfigPatch map[string]any
	var speedStartCalled, speedStopCalled, speedRunCalled bool

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 11,
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Writable: true, Digest: "digest-v1", Mode: "ip", EntryCount: 1},
				Cloudflare: client.CloudflarePoolStatus{
					Enabled: true, PoolSize: 20, Source: "https://www.cloudflare.com/ips-v4", Origin: "remote",
					Providers: []client.CDNProviderStatus{
						{ID: "cloudflare", Name: "Cloudflare", Source: "https://www.cloudflare.com/ips-v4", Origin: "remote", PoolSize: 20, UpdatedAt: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)},
						{ID: "bunny", Name: "Bunny CDN", Source: "https://api.bunny.net/system/edgeserverlist", Origin: "remote", PoolSize: 64, UpdatedAt: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)},
					},
				},
				SpeedTestSchedule: client.SpeedTestScheduleStatus{Running: false, Enabled: false, IntervalSec: 3600},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/hosts/raw":
			_ = json.NewEncoder(w).Encode(client.HostsRawDocument{
				Path: "/etc/hosts", Writable: true, Digest: "digest-v1", SizeBytes: 20, Content: "127.0.0.1 localhost\n",
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/hosts/raw":
			var req client.HostsRawWriteRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotHostsWrites = append(gotHostsWrites, req)
			_ = json.NewEncoder(w).Encode(client.ApplyOutcome{
				Action: "manual", Success: true, HostsCommitted: true, EntryCount: 1,
				Flush: client.FlushResult{Status: "ok", Attempts: 1, Successes: 1},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cloudflare/refresh":
			gotRefreshProviders = append(gotRefreshProviders, r.URL.Query().Get("provider"))
			_ = json.NewEncoder(w).Encode(client.CloudflarePoolStatus{Enabled: true, PoolSize: 64})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			lastConfigPatch = nil
			_ = json.NewDecoder(r.Body).Decode(&lastConfigPatch)
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 12})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/speed-test/status":
			_ = json.NewEncoder(w).Encode(client.SpeedTestScheduleStatus{
				Running: true, Enabled: true, IntervalSec: 1800, ApplyOnSuccess: true,
				RunCount: 2, LastAvgKBps: 450.0, LastMaxKBps: 900.0,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/speed-test/start":
			speedStartCalled = true
			_ = json.NewEncoder(w).Encode(client.SpeedTestScheduleStatus{Running: true, Enabled: true, IntervalSec: 1800})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/speed-test/stop":
			speedStopCalled = true
			_ = json.NewEncoder(w).Encode(client.SpeedTestScheduleStatus{Running: false, Enabled: true, IntervalSec: 1800})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/speed-test/run":
			speedRunCalled = true
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(client.JobSnapshot{JobID: "speed-1", Kind: "probe", Status: "running"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/jobs/speed-1":
			_ = json.NewEncoder(w).Encode(client.JobSnapshot{
				JobID: "speed-1", Kind: "probe", Status: "completed", Seq: 2,
				Report: []client.RuleProbeResult{
					{RuleID: "r1", RuleName: "Rule 1", Status: "ok", SelectedIP: "104.16.0.1", BestLatencyMs: 22.5, SpeedKBps: 780.5},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	// 2. Manual hosts commands: raw, set-raw, add (and invalid IP rejection).
	hostsFile := filepath.Join(t.TempDir(), "custom.hosts")
	if err := os.WriteFile(hostsFile, []byte("127.0.0.1 localhost\n1.1.1.1 custom.local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"hosts", "raw", "--core-url", mockCore.URL},
		{"hosts", "raw", "--json", "--core-url", mockCore.URL},
		{"hosts", "set-raw", "--file", hostsFile, "--core-url", mockCore.URL},
		{"hosts", "add", "104.16.0.1", "example.test", "--core-url", mockCore.URL},
	} {
		if code := run(args); code != 0 {
			t.Fatalf("command %v exited %d, want 0", args, code)
		}
	}
	if len(gotHostsWrites) != 2 {
		t.Fatalf("expected 2 PUT /api/v1/hosts/raw calls, got %d", len(gotHostsWrites))
	}
	if gotHostsWrites[0].ExpectedDigest != "digest-v1" || gotHostsWrites[0].CreateBackup == nil || !*gotHostsWrites[0].CreateBackup || gotHostsWrites[0].FlushDNS == nil || !*gotHostsWrites[0].FlushDNS {
		t.Fatalf("expected set-raw to populate expectedDigest and enable backup & flushDns, got %+v", gotHostsWrites[0])
	}
	if gotHostsWrites[1].ExpectedDigest != "digest-v1" || !strings.Contains(gotHostsWrites[1].Content, "104.16.0.1 example.test") {
		t.Fatalf("expected hosts add to pass expectedDigest and appended line, got %+v", gotHostsWrites[1])
	}
	if code := run([]string{"hosts", "add", "not-an-ip", "example.test", "--core-url", mockCore.URL}); code != 2 {
		t.Fatalf("expected exit 2 for invalid IP in hosts add, got %d", code)
	}

	// 3. Multi-provider CDN including bunny & cf refresh --provider bunny / all.
	for _, args := range [][]string{
		{"cf", "status", "--core-url", mockCore.URL},
		{"cf", "custom", "--provider", "bunny", "set", "185.152.64.1", "--core-url", mockCore.URL},
		{"cf", "refresh", "--core-url", mockCore.URL},
		{"cf", "refresh", "--provider", "bunny", "--core-url", mockCore.URL},
	} {
		if code := run(args); code != 0 {
			t.Fatalf("command %v exited %d, want 0", args, code)
		}
	}
	if len(gotRefreshProviders) != 2 || gotRefreshProviders[0] != "" || gotRefreshProviders[1] != "bunny" {
		t.Fatalf("expected cf refresh providers ['', 'bunny'], got %v", gotRefreshProviders)
	}
	if code := run([]string{"cf", "refresh", "--provider", "unknown", "--core-url", mockCore.URL}); code != 2 {
		t.Fatalf("expected exit 2 for invalid cf refresh provider, got %d", code)
	}

	// 4. Scheduled speed-test commands: status, set, start, run, stop.
	for _, args := range [][]string{
		{"speed-test", "status", "--core-url", mockCore.URL},
		{"speed-test", "set", "--enabled=true", "--interval", "1800", "--apply=true", "--core-url", mockCore.URL},
		{"speed-test", "start", "--core-url", mockCore.URL},
		{"speed-test", "run", "--core-url", mockCore.URL},
		{"speed-test", "stop", "--core-url", mockCore.URL},
	} {
		if code := run(args); code != 0 {
			t.Fatalf("command %v exited %d, want 0", args, code)
		}
	}
	if !speedStartCalled || !speedStopCalled || !speedRunCalled {
		t.Fatalf("expected speed-test start/stop/run endpoints to be called (start=%v stop=%v run=%v)", speedStartCalled, speedStopCalled, speedRunCalled)
	}
	stPatch, _ := lastConfigPatch["speedTestSchedule"].(map[string]any)
	if stPatch == nil || stPatch["enabled"] != true || stPatch["intervalSec"] != float64(1800) || stPatch["applyOnSuccess"] != true {
		t.Fatalf("unexpected speedTestSchedule config patch: %+v", lastConfigPatch)
	}
	if code := run([]string{"speed-test", "set", "--interval", "0", "--core-url", mockCore.URL}); code != 2 {
		t.Fatalf("expected exit 2 for --interval 0, got %d", code)
	}
}

func TestCLIDetailedLogsCommandsAndFollow(t *testing.T) {
	// 1. Flag scoping for new logs flags + trailing --json.
	for _, args := range [][]string{
		{"logs", "--level", "warn", "--min-level", "info", "--component", "proxy", "--search", "tls", "--limit", "50", "--follow", "--json"},
		{"logs", "-f", "--fields=false", "--json"},
		{"logs", "status", "--json"},
		{"logs", "level", "debug", "--json"},
		{"logs", "file", "on", "--json"},
		{"logs", "clear", "--json"},
	} {
		p, err := parseCLIArgs(args)
		if err != nil {
			t.Fatalf("parseCLIArgs(%v) failed: %v", args, err)
		}
		if p.cmd != "logs" || !p.g.asJSON {
			t.Fatalf("parseCLIArgs(%v) got cmd=%q asJSON=%v", args, p.cmd, p.g.asJSON)
		}
	}

	var lastLogsQuery string
	var lastConfigPatch map[string]any
	var clearCount atomic.Int32
	curLevel := "info"
	curFile := false

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 15,
				Logging: client.LoggingStatus{
					Level:       curLevel,
					FileEnabled: curFile,
					FilePath:    "/var/log/nh-core.log",
					FileSize:    2048,
					MaxFileMB:   10,
					MaxBackups:  3,
					RingCount:   5,
					RingCap:     2000,
					TotalLogged: 25,
					Components:  []string{"control", "proxy"},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			lastConfigPatch = nil
			_ = json.NewDecoder(r.Body).Decode(&lastConfigPatch)
			if v, ok := lastConfigPatch["logLevel"].(string); ok {
				curLevel = v
			}
			if v, ok := lastConfigPatch["logFileEnabled"].(bool); ok {
				curFile = v
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 16})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/logs":
			lastLogsQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]client.LogEntry{
				{
					Seq:       10,
					Timestamp: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC),
					Level:     "warn",
					Component: "proxy",
					Message:   "sni handshake retry",
					Fields:    map[string]any{"domain": "example.com", "attempt": 2},
				},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/logs":
			clearCount.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/events":
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			fl, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, ": connected\n\n")
			_, _ = io.WriteString(w, "id: 11\nevent: log.entry\ndata: {\"type\":\"log.entry\",\"seq\":11,\"payload\":{\"seq\":11,\"timestamp\":\"2026-12-06T12:00:01Z\",\"level\":\"info\",\"component\":\"proxy\",\"message\":\"noise\"}}\n\n")
			_, _ = io.WriteString(w, "id: 12\nevent: log.entry\ndata: {\"type\":\"log.entry\",\"seq\":12,\"payload\":{\"seq\":12,\"timestamp\":\"2026-12-06T12:00:02Z\",\"level\":\"error\",\"component\":\"proxy\",\"message\":\"tls fail\",\"fields\":{\"host\":\"a.example\"}}}\n\n")
			if fl != nil {
				fl.Flush()
			}
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	// 2. status, level, file, clear, filtered list
	for _, args := range [][]string{
		{"logs", "status", "--core-url", mockCore.URL},
		{"logs", "status", "--json", "--core-url", mockCore.URL},
		{"logs", "level", "debug", "--core-url", mockCore.URL},
		{"logs", "file", "on", "--core-url", mockCore.URL},
		{"logs", "file", "off", "--json", "--core-url", mockCore.URL},
		{"logs", "clear", "--core-url", mockCore.URL},
		{"logs", "clear", "--json", "--core-url", mockCore.URL},
		{"logs", "--level", "warn", "--min-level", "info", "--component", "proxy", "--search", "sni", "--limit", "250", "--fields=true", "--core-url", mockCore.URL},
	} {
		if code := run(args); code != 0 {
			t.Fatalf("command %v exited %d, want 0", args, code)
		}
	}
	if curLevel != "debug" || curFile != false || clearCount.Load() != 2 {
		t.Fatalf("unexpected state after logs commands: level=%q file=%v clears=%d patch=%+v", curLevel, curFile, clearCount.Load(), lastConfigPatch)
	}
	for _, want := range []string{"level=warn", "minLevel=info", "component=proxy", "q=sni", "limit=250"} {
		if !strings.Contains(lastLogsQuery, want) {
			t.Fatalf("expected %q in logs query %q", want, lastLogsQuery)
		}
	}

	// 3. Invalid arguments fail closed with exit 2.
	for _, bad := range [][]string{
		{"logs", "level", "trace", "--core-url", mockCore.URL},
		{"logs", "file", "maybe", "--core-url", mockCore.URL},
		{"logs", "--limit", "2001", "--core-url", mockCore.URL},
		{"logs", "--limit", "-1", "--core-url", mockCore.URL},
		{"logs", "--min-level", "bogus", "--core-url", mockCore.URL},
		{"logs", "unknown-sub", "--core-url", mockCore.URL},
	} {
		if code := run(bad); code != 2 {
			t.Fatalf("expected exit 2 for %v, got %d", bad, code)
		}
	}

	// 4. Structured formatting sanitizes ANSI sequences & matchesLogFilter works across fields.
	formatted := formatLogLine(client.LogEntry{
		Timestamp: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC),
		Level:     "warn",
		Component: "proxy\x1b[31m",
		Message:   "retry\x1b[0m",
		Fields:    map[string]any{"b": "val\x1b]0;pwn\x07", "a": float64(443)},
	}, true)
	if strings.Contains(formatted, "\x1b") || !strings.Contains(formatted, "a=443 b=val") {
		t.Fatalf("unexpected formatted log line: %q", formatted)
	}
	if !matchesLogFilter(client.LogEntry{Level: "error", Component: "proxy", Message: "boom", Fields: map[string]any{"host": "steam.example"}}, "", "warn", "proxy", "steam.example") {
		t.Fatalf("expected matchesLogFilter to match minLevel + component + field substring")
	}
	if matchesLogFilter(client.LogEntry{Level: "info", Component: "proxy", Message: "ok"}, "", "warn", "proxy", "") {
		t.Fatalf("expected info entry to be excluded by minLevel=warn")
	}

	// 5. --follow (-f) streams live SSE entries without passing ?cursor= and exits 0 cleanly on context cancel.
	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	defer cli.Close()
	followCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if code := runLogsCommand(followCtx, cli, []string{"-f", "--min-level", "warn", "--component", "proxy"}, false); code != 0 {
		t.Fatalf("expected logs -f to exit 0 on context cancel, got %d", code)
	}
}

func TestCLIIPAutoUpdateClearCustomFeedsAndFollowNoCursor(t *testing.T) {
	var rawPatches []string
	var sseCursor string

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 4,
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
			raw, _ := io.ReadAll(r.Body)
			rawPatches = append(rawPatches, string(raw))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 5})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ip-update/status":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.IPAutoUpdateStatus{Enabled: true, IntervalSec: 3600})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/logs":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]client.LogEntry{{Seq: 42, Level: "info", Component: "core", Message: "init"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/events":
			sseCursor = r.URL.Query().Get("cursor")
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			fl, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, ": connected\n\n")
			if fl != nil {
				fl.Flush()
			}
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	// `nhctl ip-update config --feeds ""` MUST send `"customFeedUrls":[]` in JSON.
	if code := run([]string{"ip-update", "config", "--feeds", "", "--core-url", mockCore.URL}); code != 0 {
		t.Fatalf("ip-update config --feeds '' exited %d, want 0", code)
	}
	// Omitting --feeds MUST omit customFeedUrls from the patch.
	if code := run([]string{"ip-update", "config", "--interval", "1800", "--core-url", mockCore.URL}); code != 0 {
		t.Fatalf("ip-update config --interval 1800 exited %d, want 0", code)
	}
	if len(rawPatches) != 2 {
		t.Fatalf("expected 2 PATCH calls, got %d", len(rawPatches))
	}
	if !strings.Contains(rawPatches[0], `"customFeedUrls":[]`) {
		t.Fatalf("expected --feeds '' to serialize \"customFeedUrls\":[], got %s", rawPatches[0])
	}
	if strings.Contains(rawPatches[1], "customFeedUrls") {
		t.Fatalf("expected omitted --feeds to leave customFeedUrls out of patch, got %s", rawPatches[1])
	}

	// `nhctl logs -f` MUST NOT send LogEntry.Seq (42) as EventBus ?cursor=.
	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	defer cli.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	if code := runLogsCommand(ctx, cli, []string{"-f"}, false); code != 0 {
		t.Fatalf("expected logs -f to exit 0, got %d", code)
	}
	if sseCursor != "" {
		t.Fatalf("expected logs -f to connect to /api/v1/events without ?cursor=, got %q", sseCursor)
	}
}

func TestCLIIntervalBoundsSchedulerZeroHostnameAndUpdate(t *testing.T) {
	var lastSchedBody string
	var lastConfigBody string
	var lastSubBody string

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 7,
				Info:          client.CoreInfo{Version: "1.4.3", InstanceID: "inst-cli-1"},
				IPAutoUpdate:  client.IPAutoUpdateStatus{Enabled: true, IntervalSec: 3600, AttemptsPerInterval: 3, RetryBackoffSec: 30},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/scheduler/start":
			raw, _ := io.ReadAll(r.Body)
			lastSchedBody = string(raw)
			_ = json.NewEncoder(w).Encode(client.SchedulerStatus{Running: true})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			raw, _ := io.ReadAll(r.Body)
			lastConfigBody = string(raw)
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 8})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ip-update/status":
			_ = json.NewEncoder(w).Encode(client.IPAutoUpdateStatus{Enabled: true, IntervalSec: 3600, RetryBackoffSec: 0})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/speed-test/status":
			_ = json.NewEncoder(w).Encode(client.SpeedTestScheduleStatus{Enabled: true, IntervalSec: 60})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/subscriptions":
			raw, _ := io.ReadAll(r.Body)
			lastSubBody = string(raw)
			_ = json.NewEncoder(w).Encode(client.SubscriptionsResponse{Version: 2})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	// 1. scheduler start forwards explicit --refresh 0 via fs.Visit, rejects both-0 and out-of-range.
	if code := run([]string{"scheduler", "start", "--refresh", "0", "--health", "60", "--core-url", mockCore.URL}); code != 0 {
		t.Fatalf("scheduler start --refresh 0 --health 60 exited %d", code)
	}
	if !strings.Contains(lastSchedBody, `"refreshIntervalSec":0`) || !strings.Contains(lastSchedBody, `"healthCheckSec":60`) {
		t.Fatalf("expected explicit 0 refreshIntervalSec forwarded, got %s", lastSchedBody)
	}
	for _, bad := range [][]string{
		{"scheduler", "start", "--refresh", "0", "--health", "0", "--core-url", mockCore.URL},
		{"scheduler", "start", "--refresh", "5", "--core-url", mockCore.URL},
		{"scheduler", "start", "--health", "604801", "--core-url", mockCore.URL},
	} {
		if code := run(bad); code != 2 {
			t.Fatalf("expected exit 2 for %v, got %d", bad, code)
		}
	}

	// 2. ip-update config allows --retry-backoff 0 and enforces Core bounds.
	if code := run([]string{"ip-update", "config", "--retry-backoff", "0", "--core-url", mockCore.URL}); code != 0 {
		t.Fatalf("ip-update config --retry-backoff 0 exited %d", code)
	}
	if !strings.Contains(lastConfigBody, `"retryBackoffSec":0`) {
		t.Fatalf("expected retryBackoffSec:0 in PATCH body, got %s", lastConfigBody)
	}
	for _, bad := range [][]string{
		{"ip-update", "config", "--interval", "59", "--core-url", mockCore.URL},
		{"ip-update", "config", "--interval", "604801", "--core-url", mockCore.URL},
		{"ip-update", "config", "--attempts", "0", "--core-url", mockCore.URL},
		{"ip-update", "config", "--attempts", "121", "--core-url", mockCore.URL},
		{"ip-update", "config", "--retry-backoff", "-1", "--core-url", mockCore.URL},
		{"ip-update", "config", "--retry-backoff", "3601", "--core-url", mockCore.URL},
	} {
		if code := run(bad); code != 2 {
			t.Fatalf("expected exit 2 for %v, got %d", bad, code)
		}
	}

	// 3. speed-test set and sub add bounds.
	for _, bad := range [][]string{
		{"speed-test", "set", "--interval", "59", "--core-url", mockCore.URL},
		{"speed-test", "set", "--interval", "86401", "--core-url", mockCore.URL},
		{"sub", "add", "--id", "s1", "--url", "https://example.com/r.yaml", "--interval", "59", "--core-url", mockCore.URL},
		{"sub", "add", "--id", "s1", "--url", "https://example.com/r.yaml", "--interval", "2592001", "--core-url", mockCore.URL},
	} {
		if code := run(bad); code != 2 {
			t.Fatalf("expected exit 2 for %v, got %d", bad, code)
		}
	}
	if code := run([]string{"speed-test", "set", "--interval", "60", "--core-url", mockCore.URL}); code != 0 {
		t.Fatalf("speed-test set --interval 60 exited %d", code)
	}
	if code := run([]string{"sub", "add", "--id", "s1", "--url", "https://example.com/r.yaml", "--interval", "0", "--core-url", mockCore.URL}); code != 0 {
		t.Fatalf("sub add --interval 0 exited %d", code)
	}
	if !strings.Contains(lastSubBody, `"id":"s1"`) {
		t.Fatalf("expected subscription POST body, got %s", lastSubBody)
	}

	// 4. hosts add rejects non-ASCII, double-dot, and URL hostnames.
	for _, badDom := range []string{".", "bad..example.com", "https://example.com", "foo/bar"} {
		if code := run([]string{"hosts", "add", "104.16.0.1", badDom, "--core-url", mockCore.URL}); code != 2 {
			t.Fatalf("expected exit 2 for hosts add domain %q, got %d", badDom, code)
		}
	}

	// 5. nhctl update check / apply CLI parsing & execution.
	pCheck, err := parseCLIArgs([]string{"update", "check", "--json"})
	if err != nil || pCheck.cmd != "update" || !pCheck.g.asJSON {
		t.Fatalf("parseCLIArgs(update check --json) = (%+v, %v)", pCheck, err)
	}
	pApply, err := parseCLIArgs([]string{"update", "apply", "--yes", "--json"})
	if err != nil || pApply.cmd != "update" || !pApply.g.asJSON {
		t.Fatalf("parseCLIArgs(update apply --yes --json) = (%+v, %v)", pApply, err)
	}

	origCheck, origApply := updaterCheckFn, updaterApplyFn
	defer func() {
		updaterCheckFn = origCheck
		updaterApplyFn = origApply
	}()
	checkCalls := 0
	updaterCheckFn = func(_ context.Context, cur string) (updater.CheckResult, error) {
		checkCalls++
		return updater.CheckResult{
			CurrentVersion:  cur,
			LatestVersion:   "1.5.0",
			UpdateAvailable: true,
			ReleaseURL:      "https://github.com/Codfish789/NetworkHelper-TUI/releases/tag/v1.5.0",
			AssetName:       "nhctl-linux-amd64",
			AssetURL:        "https://github.com/Codfish789/NetworkHelper-TUI/releases/download/v1.5.0/nhctl-linux-amd64",
			ChecksumsURL:    "https://github.com/Codfish789/NetworkHelper-TUI/releases/download/v1.5.0/SHA256SUMS.txt",
			SHA256Available: true,
		}, nil
	}
	applyCalled := false
	var appliedCheck updater.CheckResult
	updaterApplyFn = func(_ context.Context, checked updater.CheckResult, opts updater.ApplyOptions) (updater.ApplyResult, error) {
		applyCalled = true
		appliedCheck = checked
		return updater.ApplyResult{
			PreviousVersion: opts.CurrentVersion,
			UpdatedVersion:  checked.LatestVersion,
			Updated:         true,
			ExecutablePath:  "/usr/local/bin/nhctl",
			SHA256:          strings.Repeat("b", 64),
			Message:         "updated",
		}, nil
	}
	if code := run([]string{"update", "check", "--json"}); code != 0 {
		t.Fatalf("update check --json exited %d", code)
	}
	if code := run([]string{"update", "apply", "--json"}); code != 2 {
		t.Fatalf("expected update apply --json without --yes to exit 2, got %d", code)
	}
	checkCalls = 0
	if code := run([]string{"update", "apply", "--yes", "--json"}); code != 0 || !applyCalled {
		t.Fatalf("update apply --yes --json exited %d (applyCalled=%v)", code, applyCalled)
	}
	if checkCalls != 1 || appliedCheck.LatestVersion != "1.5.0" || !strings.HasSuffix(appliedCheck.AssetURL, "nhctl-linux-amd64") {
		t.Fatalf("expected single fetch passing confirmed CheckResult to ApplyChecked, got checkCalls=%d appliedCheck=%+v", checkCalls, appliedCheck)
	}
	if code := run([]string{"update", "bogus"}); code != 2 {
		t.Fatalf("expected exit 2 for unknown update subcommand, got %d", code)
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()
	defer func() {
		os.Stdout = orig
	}()
	fn()
	_ = w.Close()
	os.Stdout = orig
	out := <-done
	_ = r.Close()
	return out
}

func TestPass9CLIHardeningCommandsAndLogsFollow(t *testing.T) {
	// 1. --secret-file, --webui-token-file, and --webui-tls-key reject world-readable files.
	secDir := t.TempDir()
	secFile := filepath.Join(secDir, "core.secret")
	if err := os.WriteFile(secFile, []byte("super-secret-token-0123456789\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setCLITestFileWorldReadable(t, secFile)
	if _, err := readSecretFromFileOrEnv(secFile, "UNUSED_ENV"); err == nil {
		t.Fatalf("expected world-readable secret file to be rejected")
	}
	if code := run([]string{"--secret-file", secFile, "status"}); code != 2 {
		t.Fatalf("expected exit 2 for world-readable --secret-file, got %d", code)
	}
	if code := run([]string{"webui", "--data-dir", secDir, "--webui-auth", "--webui-token-file", secFile}); code != 2 {
		t.Fatalf("expected exit 2 for world-readable --webui-token-file, got %d", code)
	}
	if code := run([]string{"webui", "--data-dir", secDir, "--webui-tls-cert", secFile, "--webui-tls-key", secFile}); code != 2 {
		t.Fatalf("expected exit 2 for world-readable --webui-tls-key, got %d", code)
	}
	setCLITestFilePrivate(t, secFile)
	if got, err := readSecretFromFileOrEnv(secFile, "UNUSED_ENV"); err != nil || got != "super-secret-token-0123456789" {
		t.Fatalf("expected owner-private secret file to succeed, got %q err=%v", got, err)
	}

	// 2. nhctl version --json and nhctl core status/stop/path --json emit valid JSON.
	verOut := captureStdout(t, func() {
		if code := run([]string{"version", "--json"}); code != 0 {
			t.Errorf("version --json exited %d", code)
		}
	})
	var verObj map[string]any
	if err := json.Unmarshal([]byte(verOut), &verObj); err != nil || verObj["version"] == "" || verObj["protocolVersion"] == "" {
		t.Fatalf("expected valid JSON from `version --json`, got %q (err=%v)", verOut, err)
	}

	fakeCoreBin := filepath.Join(secDir, "networkhelper-core")
	if err := os.WriteFile(fakeCoreBin, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	pathOut := captureStdout(t, func() {
		if code := run([]string{"core", "path", "--core-bin", fakeCoreBin, "--json"}); code != 0 {
			t.Errorf("core path --json exited %d", code)
		}
	})
	var pathObj map[string]any
	if err := json.Unmarshal([]byte(pathOut), &pathObj); err != nil || pathObj["path"] == "" {
		t.Fatalf("expected valid JSON from `core path --json`, got %q (err=%v)", pathOut, err)
	}

	// 3. Mock Core for  (persisted vs active SNI mode),  (redirect & resolvers),
	//     (core status/stop --json),  (fs.Bool flags),  (TTY sanitization).
	var redirectInstalls, redirectRemoves, coreShutdowns int
	var lastResolverDomain string
	var lastRule client.Rule
	var lastModePatch map[string]any
	rawHostsWithANSI := "127.0.0.1 localhost\n# \x1b[31mEVIL\x1b[0m\n"
	rawRulesWithANSI := "rules:\n  - id: r1\n    note: \"\x1b]0;pwn\x07ok\"\n"

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				Info:          client.CoreInfo{Version: "1.4.3", OS: "linux", Arch: "amd64", PID: 4242, Mode: "service", ProtocolVersion: "1.0"},
				ConfigVersion: 7,
				Config:        map[string]any{"proxy": map[string]any{"sniMode": "auto"}},
				Modes:         client.ModeStatus{HostsOptimize: true, SNIGuard: true, EffectiveMode: "combined"},
				Proxy:         client.ProxyStatus{Running: true, Listen: "127.0.0.1:443", SNIMode: "none", RestartRequired: true},
				Redirect:      client.RedirectStatus{Supported: true, Needed: true, Installed: false, LoopbackIP: "127.0.0.1", TargetPort: 8443},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			_ = json.NewDecoder(r.Body).Decode(&lastModePatch)
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 8})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/redirect/install":
			redirectInstalls++
			_ = json.NewEncoder(w).Encode(client.RedirectStatus{Supported: true, Needed: true, Installed: true, LoopbackIP: "127.0.0.1", TargetPort: 8443})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/redirect/remove":
			redirectRemoves++
			_ = json.NewEncoder(w).Encode(client.RedirectStatus{Supported: true, Needed: true, Installed: false, LoopbackIP: "127.0.0.1", TargetPort: 8443})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/jobs/resolvers":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastResolverDomain, _ = body["domain"].(string)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(client.JobSnapshot{JobID: "res-1", Kind: "resolvers", Status: "running"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/jobs/res-1":
			_ = json.NewEncoder(w).Encode(client.JobSnapshot{
				JobID:  "res-1",
				Kind:   "resolvers",
				Status: "completed",
				Report: []client.ResolverNodeResult{
					{Name: "Cloudflare DoH", Type: "doh", Address: "https://1.1.1.1/dns-query", Success: true, LatencyMs: 12.3, IPs: []string{"104.16.0.1"}},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/shutdown":
			coreShutdowns++
			_ = json.NewEncoder(w).Encode(map[string]any{"shuttingDown": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/hosts/raw":
			_ = json.NewEncoder(w).Encode(client.HostsRawDocument{Path: "/etc/hosts", Writable: true, Digest: "d1", Content: rawHostsWithANSI})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/rules/export":
			w.Header().Set("Content-Type", "application/yaml")
			_, _ = io.WriteString(w, rawRulesWithANSI)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/rules":
			_ = json.NewDecoder(r.Body).Decode(&lastRule)
			_ = json.NewEncoder(w).Encode(client.RulesResponse{Version: 2, Rules: []client.Rule{lastRule}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	// status and proxy status display "auto (active: none)" when persisted config differs from running proxy.
	statusOut := captureStdout(t, func() {
		if code := run([]string{"status", "--core-url", mockCore.URL}); code != 0 {
			t.Errorf("status exited %d", code)
		}
	})
	if !strings.Contains(statusOut, "sni=auto (active: none)") {
		t.Fatalf("expected status to show persisted+active SNI mode, got:\n%s", statusOut)
	}
	proxyOut := captureStdout(t, func() {
		if code := run([]string{"proxy", "status", "--core-url", mockCore.URL}); code != 0 {
			t.Errorf("proxy status exited %d", code)
		}
	})
	if !strings.Contains(proxyOut, "SNI Mode        : auto (active: none)") {
		t.Fatalf("expected proxy status to show persisted+active SNI mode, got:\n%s", proxyOut)
	}

	// redirect status/install/remove & resolvers bench (text + --json).
	redirOut := captureStdout(t, func() {
		if code := run([]string{"redirect", "status", "--json", "--core-url", mockCore.URL}); code != 0 {
			t.Errorf("redirect status --json exited %d", code)
		}
	})
	var redirSt client.RedirectStatus
	if err := json.Unmarshal([]byte(redirOut), &redirSt); err != nil || !redirSt.Supported || redirSt.TargetPort != 8443 {
		t.Fatalf("unexpected redirect status JSON: %q err=%v", redirOut, err)
	}
	if code := run([]string{"redirect", "install", "--json", "--core-url", mockCore.URL}); code != 0 || redirectInstalls != 1 {
		t.Fatalf("redirect install failed: code=%d installs=%d", code, redirectInstalls)
	}
	if code := run([]string{"redirect", "remove", "--core-url", mockCore.URL}); code != 0 || redirectRemoves != 1 {
		t.Fatalf("redirect remove failed: code=%d removes=%d", code, redirectRemoves)
	}

	resOut := captureStdout(t, func() {
		if code := run([]string{"resolvers", "bench", "--domain", "github.com", "--json", "--core-url", mockCore.URL}); code != 0 {
			t.Errorf("resolvers bench --json exited %d", code)
		}
	})
	if lastResolverDomain != "github.com" || !strings.Contains(resOut, "Cloudflare DoH") {
		t.Fatalf("unexpected resolvers bench result: domain=%q out=%q", lastResolverDomain, resOut)
	}

	// core status --json & core stop --json.
	coreStOut := captureStdout(t, func() {
		if code := run([]string{"core", "status", "--json", "--core-url", mockCore.URL}); code != 0 {
			t.Errorf("core status --json exited %d", code)
		}
	})
	var coreStObj map[string]any
	if err := json.Unmarshal([]byte(coreStOut), &coreStObj); err != nil || coreStObj["running"] != true {
		t.Fatalf("unexpected core status JSON: %q err=%v", coreStOut, err)
	}
	coreStopOut := captureStdout(t, func() {
		if code := run([]string{"core", "stop", "--json", "--core-url", mockCore.URL}); code != 0 {
			t.Errorf("core stop --json exited %d", code)
		}
	})
	if coreShutdowns != 1 || !strings.Contains(coreStopOut, `"stopped": true`) {
		t.Fatalf("unexpected core stop --json: shutdowns=%d out=%q", coreShutdowns, coreStopOut)
	}

	// standardized fs.Bool flags work both bare (--flag) and explicit (--flag=false).
	if code := run([]string{"mode", "--hosts-optimize", "--sni-guard=false", "--core-url", mockCore.URL}); code != 0 {
		t.Fatalf("mode bool flags exited %d", code)
	}
	if lastModePatch["hostsOptimize"] != true || lastModePatch["sniGuard"] != false {
		t.Fatalf("unexpected mode patch: %+v", lastModePatch)
	}
	if code := run([]string{"rules", "add", "--id", "bool-rule", "--domains", "example.com", "--enabled=false", "--force-cloudflare", "--core-url", mockCore.URL}); code != 0 {
		t.Fatalf("rules add bool flags exited %d", code)
	}
	if lastRule.ID != "bool-rule" || lastRule.Enabled || !lastRule.ForceCloudflare {
		t.Fatalf("unexpected rules add bool result: %+v", lastRule)
	}

	// hosts raw & rules export sanitize ANSI escapes on TTY, preserve raw bytes when piped.
	origIsTTY := stdoutIsTerminalFn
	defer func() { stdoutIsTerminalFn = origIsTTY }()

	stdoutIsTerminalFn = func() bool { return true }
	ttyHosts := captureStdout(t, func() {
		if code := run([]string{"hosts", "raw", "--core-url", mockCore.URL}); code != 0 {
			t.Errorf("hosts raw TTY exited %d", code)
		}
	})
	if strings.Contains(ttyHosts, "\x1b") || !strings.Contains(ttyHosts, "127.0.0.1 localhost") {
		t.Fatalf("expected hosts raw on TTY to strip ANSI escapes while preserving newlines, got %q", ttyHosts)
	}
	ttyRules := captureStdout(t, func() {
		if code := run([]string{"rules", "export", "--core-url", mockCore.URL}); code != 0 {
			t.Errorf("rules export TTY exited %d", code)
		}
	})
	if strings.Contains(ttyRules, "\x1b") || strings.Contains(ttyRules, "\x07") || !strings.Contains(ttyRules, "id: r1") {
		t.Fatalf("expected rules export on TTY to strip OSC/control bytes, got %q", ttyRules)
	}

	stdoutIsTerminalFn = func() bool { return false }
	pipedHosts := captureStdout(t, func() {
		if code := run([]string{"hosts", "raw", "--core-url", mockCore.URL}); code != 0 {
			t.Errorf("hosts raw piped exited %d", code)
		}
	})
	if pipedHosts != rawHostsWithANSI {
		t.Fatalf("expected piped hosts raw to be lossless, got %q want %q", pipedHosts, rawHostsWithANSI)
	}
	pipedRules := captureStdout(t, func() {
		if code := run([]string{"rules", "export", "--core-url", mockCore.URL}); code != 0 {
			t.Errorf("rules export piped exited %d", code)
		}
	})
	if pipedRules != rawRulesWithANSI {
		t.Fatalf("expected piped rules export to be lossless, got %q want %q", pipedRules, rawRulesWithANSI)
	}

	// logs -f --limit 0 suppresses historic dump on resync_required AND auto-reconnects on SSE EOF!
	origRetryBase := logsFollowRetryBase
	origRetryMax := logsFollowRetryMax
	logsFollowRetryBase = 10 * time.Millisecond
	logsFollowRetryMax = 30 * time.Millisecond
	defer func() {
		logsFollowRetryBase = origRetryBase
		logsFollowRetryMax = origRetryMax
	}()

	var sseConnects int
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	sseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/snapshot":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"info":{"instanceId":"inst-sse-1"}}`)
		case "/api/v1/logs":
			w.Header().Set("Content-Type", "application/json")
			// Empty initially so lastSeq stays 0 (testing SuppressUnanchored on resync_required).
			_, _ = io.WriteString(w, `[]`)
		case "/api/v1/events":
			sseConnects++
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			fl, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, ": connected\n\n")
			if sseConnects == 1 {
				// First stream sends resync_required + entry seq=1 then closes cleanly (EOF) to trigger reconnect!
				_, _ = io.WriteString(w, "id: 1\nevent: resync_required\ndata: {\"instanceId\":\"inst-sse-1\",\"type\":\"resync_required\",\"seq\":1}\n\n")
				_, _ = io.WriteString(w, "id: 2\nevent: log.entry\ndata: {\"instanceId\":\"inst-sse-1\",\"type\":\"log.entry\",\"seq\":2,\"payload\":{\"seq\":1,\"level\":\"info\",\"component\":\"core\",\"message\":\"before-eof\"}}\n\n")
				if fl != nil {
					fl.Flush()
				}
				return
			}
			// Second stream (after auto-reconnect) delivers seq=2 and cancels ctx cleanly!
			_, _ = io.WriteString(w, "id: 3\nevent: log.entry\ndata: {\"instanceId\":\"inst-sse-1\",\"type\":\"log.entry\",\"seq\":3,\"payload\":{\"seq\":2,\"level\":\"warn\",\"component\":\"proxy\",\"message\":\"after-reconnect\"}}\n\n")
			if fl != nil {
				fl.Flush()
			}
			go func() {
				time.Sleep(25 * time.Millisecond)
				cancel()
			}()
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer sseSrv.Close()

	sseCli := client.New(client.Config{HTTPURL: sseSrv.URL})
	defer sseCli.Close()
	followOut := captureStdout(t, func() {
		if code := runLogsCommand(ctx, sseCli, []string{"-f", "--limit", "0"}, false); code != 0 {
			t.Errorf("logs -f --limit 0 exited %d", code)
		}
	})
	if sseConnects < 2 || !strings.Contains(followOut, "before-eof") || !strings.Contains(followOut, "after-reconnect") {
		t.Fatalf("expected logs -f to reconnect across EOF (connects=%d) and print both entries, got:\n%s", sseConnects, followOut)
	}
}

func TestHardeningCLIDefaultWebUIAuthIPCGatingAndJSONControlEscaping(t *testing.T) {
	// 1. --webui-auth defaults to true and can be explicitly disabled with --webui-auth=false.
	pDef, err := parseCLIArgs([]string{"webui"})
	if err != nil {
		t.Fatalf("parseCLIArgs(webui): %v", err)
	}
	if !pDef.g.webuiAuth || pDef.seen["webui-auth"] {
		t.Fatalf("expected default webuiAuth=true with seen=false, got val=%v seen=%v", pDef.g.webuiAuth, pDef.seen["webui-auth"])
	}
	pOff, err := parseCLIArgs([]string{"webui", "--webui-auth=false"})
	if err != nil {
		t.Fatalf("parseCLIArgs(webui --webui-auth=false): %v", err)
	}
	if pOff.g.webuiAuth || !pOff.seen["webui-auth"] {
		t.Fatalf("expected explicit --webui-auth=false to set webuiAuth=false with seen=true, got val=%v seen=%v", pOff.g.webuiAuth, pOff.seen["webui-auth"])
	}

	// 2. Ambient NETWORKHELPER_CORE_IPC populates g.coreIPC without setting seen["core-ipc"]
	//    so InstallService never silently adopts ambient IPC paths.
	t.Setenv("NETWORKHELPER_CORE_IPC", `\\.\pipe\ambient-ignored`)
	pAmb, err := parseCLIArgs([]string{"service", "status"})
	if err != nil {
		t.Fatalf("parseCLIArgs(service status): %v", err)
	}
	if pAmb.seen["core-ipc"] {
		t.Fatalf("ambient NETWORKHELPER_CORE_IPC must NOT mark seen['core-ipc']=true")
	}
	pExp, err := parseCLIArgs([]string{"service", "status", "--core-ipc", `\\.\pipe\explicit`})
	if err != nil {
		t.Fatalf("parseCLIArgs(service status --core-ipc): %v", err)
	}
	if !pExp.seen["core-ipc"] || pExp.g.coreIPC != `\\.\pipe\explicit` {
		t.Fatalf("explicit --core-ipc should mark seen['core-ipc']=true, got seen=%v val=%q", pExp.seen["core-ipc"], pExp.g.coreIPC)
	}

	// 3. printJSON and printJSONLine escape C1 controls (U+0080..U+009F), DEL (U+007F),
	//    and Unicode Bidi overrides (U+202A..U+202E, U+2066..U+2069) as \uXXXX while remaining valid JSON.
	payload := map[string]string{
		"msg": "a\u007fb\u0080c\u009b31md\u009de\u202ef\u2066g\u2069你好",
	}
	outPretty := captureStdout(t, func() { printJSON(payload) })
	outLine := captureStdout(t, func() { printJSONLine(payload) })
	for name, raw := range map[string]string{"printJSON": outPretty, "printJSONLine": outLine} {
		for _, rawForbidden := range []string{"\x7f", "\u0080", "\u009b", "\u009d", "\u202e", "\u2066", "\u2069"} {
			if strings.Contains(raw, rawForbidden) {
				t.Errorf("%s emitted unescaped terminal control/bidi rune %q in %q", name, rawForbidden, raw)
			}
		}
		for _, wantEsc := range []string{`\u007f`, `\u0080`, `\u009b`, `\u009d`, `\u202e`, `\u2066`, `\u2069`} {
			if !strings.Contains(raw, wantEsc) {
				t.Errorf("%s missing expected escape %s in %q", name, wantEsc, raw)
			}
		}
		var roundTrip map[string]string
		if err := json.Unmarshal([]byte(raw), &roundTrip); err != nil {
			t.Errorf("%s emitted invalid JSON: %v (%q)", name, err, raw)
		} else if roundTrip["msg"] != payload["msg"] {
			t.Errorf("%s round-trip mismatch: got %q want %q", name, roundTrip["msg"], payload["msg"])
		}
	}
}

func captureStdoutAndStderr(t *testing.T, fn func()) (string, string) {
	t.Helper()
	origOut := os.Stdout
	origErr := os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = outR.Close()
		_ = outW.Close()
		t.Fatalf("stderr pipe: %v", err)
	}
	os.Stdout = outW
	os.Stderr = errW

	var outBuf, errBuf bytes.Buffer
	outDone := make(chan struct{})
	errDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(&outBuf, outR)
		close(outDone)
	}()
	go func() {
		_, _ = io.Copy(&errBuf, errR)
		close(errDone)
	}()

	func() {
		defer func() {
			_ = outW.Close()
			_ = errW.Close()
			os.Stdout = origOut
			os.Stderr = origErr
		}()
		fn()
	}()
	<-outDone
	<-errDone
	_ = outR.Close()
	_ = errR.Close()
	return outBuf.String(), errBuf.String()
}

func TestIPUpdateRunAndStatusExitCodes(t *testing.T) {
	var runStatus int
	var runResp client.IPAutoUpdateStatus
	var runErrEnvelope *client.ErrorEnvelope
	statusResp := client.IPAutoUpdateStatus{
		Running:       false,
		Enabled:       true,
		IntervalSec:   3600,
		TotalAttempts: 5,
		LastPoolSize:  42,
		LastError:     "historical fetch timeout",
	}

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ip-update/run":
			if runErrEnvelope != nil {
				w.WriteHeader(runStatus)
				_ = json.NewEncoder(w).Encode(runErrEnvelope)
				return
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(runResp)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ip-update/status":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(statusResp)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	// 1. Successful ip-update run returns exit 0 with JSON on stdout and empty stderr.
	runErrEnvelope = nil
	runResp = client.IPAutoUpdateStatus{
		Running:       true,
		Enabled:       true,
		IntervalSec:   3600,
		TotalAttempts: 6,
		LastPoolSize:  64,
		LastError:     "",
	}
	var code int
	stdout, stderr := captureStdoutAndStderr(t, func() {
		code = run([]string{"ip-update", "run", "--json", "--core-url", mockCore.URL})
	})
	if code != 0 {
		t.Fatalf("expected exit 0 on successful ip-update run, got %d (stderr=%q)", code, stderr)
	}
	if strings.TrimSpace(stderr) != "" {
		t.Fatalf("expected empty stderr on successful ip-update run, got %q", stderr)
	}
	var decoded client.IPAutoUpdateStatus
	if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
		t.Fatalf("expected valid JSON stdout on success, got err=%v stdout=%q", err, stdout)
	}
	if decoded.LastPoolSize != 64 || decoded.LastError != "" {
		t.Fatalf("unexpected decoded success status: %+v", decoded)
	}

	// 2. Failed ip-update attempt with HTTP 200 and non-empty lastError keeps pure JSON on stdout,
	//    writes an explanatory error to stderr, and returns non-zero exit code.
	runResp = client.IPAutoUpdateStatus{
		Running:       false,
		Enabled:       true,
		IntervalSec:   3600,
		TotalAttempts: 7,
		LastPoolSize:  0,
		LastError:     "refresh failed",
	}
	stdout, stderr = captureStdoutAndStderr(t, func() {
		code = run([]string{"ip-update", "run", "--json", "--core-url", mockCore.URL})
	})
	if code == 0 {
		t.Fatalf("expected non-zero exit code when ip-update run returns lastError, got 0")
	}
	if !strings.Contains(stderr, "refresh failed") {
		t.Fatalf("expected stderr to explain lastError, got %q", stderr)
	}
	var failedDecoded client.IPAutoUpdateStatus
	if err := json.Unmarshal([]byte(stdout), &failedDecoded); err != nil {
		t.Fatalf("expected stdout to remain valid JSON on failed attempt, got err=%v stdout=%q", err, stdout)
	}
	if failedDecoded.LastError != "refresh failed" {
		t.Fatalf("expected JSON lastError=%q, got %q", "refresh failed", failedDecoded.LastError)
	}

	// 3. Busy job conflict (HTTP 409) returns non-zero exit code with stderr message.
	runStatus = http.StatusConflict
	runErrEnvelope = &client.ErrorEnvelope{
		Error: client.APIError{
			Code:      "JOB_BUSY",
			Message:   "another job is already running",
			Retryable: true,
		},
	}
	stdout, stderr = captureStdoutAndStderr(t, func() {
		code = run([]string{"ip-update", "run", "--json", "--core-url", mockCore.URL})
	})
	if code == 0 {
		t.Fatalf("expected non-zero exit code on 409 JOB_BUSY, got 0")
	}
	if strings.TrimSpace(stdout) != "" {
		t.Fatalf("expected empty stdout on 409 JOB_BUSY, got %q", stdout)
	}
	if !strings.Contains(stderr, "JOB_BUSY") {
		t.Fatalf("expected stderr to mention JOB_BUSY, got %q", stderr)
	}

	// 4. Read-only ip-update status still exits 0 even when historical lastError is non-empty.
	stdout, stderr = captureStdoutAndStderr(t, func() {
		code = run([]string{"ip-update", "status", "--json", "--core-url", mockCore.URL})
	})
	if code != 0 {
		t.Fatalf("expected ip-update status --json to exit 0 with historical lastError, got %d (stderr=%q)", code, stderr)
	}
	if strings.TrimSpace(stderr) != "" {
		t.Fatalf("expected empty stderr on ip-update status, got %q", stderr)
	}
	var stDecoded client.IPAutoUpdateStatus
	if err := json.Unmarshal([]byte(stdout), &stDecoded); err != nil || stDecoded.LastError != "historical fetch timeout" {
		t.Fatalf("unexpected ip-update status --json output: err=%v decoded=%+v", err, stDecoded)
	}

	stdout, stderr = captureStdoutAndStderr(t, func() {
		code = run([]string{"ip-update", "status", "--core-url", mockCore.URL})
	})
	if code != 0 {
		t.Fatalf("expected text ip-update status to exit 0 with historical lastError, got %d (stderr=%q)", code, stderr)
	}
	if !strings.Contains(stdout, "historical fetch timeout") {
		t.Fatalf("expected text ip-update status to include Last Error, got %q", stdout)
	}

	// 5. Connection error returns non-zero exit code and writes to stderr.
	closedSrv := httptest.NewServer(http.NotFoundHandler())
	closedURL := closedSrv.URL
	closedSrv.Close()
	_, stderr = captureStdoutAndStderr(t, func() {
		code = run([]string{"ip-update", "run", "--json", "--core-url", closedURL})
	})
	if code == 0 {
		t.Fatalf("expected non-zero exit code on connection error, got 0")
	}
	if strings.TrimSpace(stderr) == "" {
		t.Fatalf("expected stderr error message on connection error")
	}
}

func TestApplyOutcomeAndSubscriptionSyncExitCodes(t *testing.T) {
	var nextOutcome client.ApplyOutcome
	var nextSubSync client.SubscriptionSyncResult
	var nextSubSyncAll []client.SubscriptionSyncResult

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/hosts/apply":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(client.JobSnapshot{JobID: "apply-1", Kind: "apply", Status: "running"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/jobs/apply-1":
			_ = json.NewEncoder(w).Encode(client.JobSnapshot{JobID: "apply-1", Kind: "apply", Status: "completed", Report: nextOutcome})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/hosts/restore":
			_ = json.NewEncoder(w).Encode(nextOutcome)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/hosts/restore/bk-1":
			_ = json.NewEncoder(w).Encode(nextOutcome)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/hosts/raw":
			_ = json.NewEncoder(w).Encode(client.HostsRawDocument{Path: "/etc/hosts", Writable: true, Digest: "d1", Content: "127.0.0.1 localhost\n"})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/hosts/raw":
			_ = json.NewEncoder(w).Encode(nextOutcome)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/subscriptions/s1/sync":
			_ = json.NewEncoder(w).Encode(nextSubSync)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/subscriptions/sync-all":
			_ = json.NewEncoder(w).Encode(nextSubSyncAll)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	hostsFile := filepath.Join(t.TempDir(), "hosts.txt")
	if err := os.WriteFile(hostsFile, []byte("127.0.0.1 localhost\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	outcomeCmds := []struct {
		name string
		args []string
	}{
		{"apply", []string{"apply", "--json", "--core-url", mockCore.URL}},
		{"restore", []string{"restore", "--json", "--core-url", mockCore.URL}},
		{"hosts-set-raw-json", []string{"hosts", "set-raw", "--file", hostsFile, "--json", "--core-url", mockCore.URL}},
		{"hosts-add-json", []string{"hosts", "add", "104.16.0.1", "example.com", "--json", "--core-url", mockCore.URL}},
		{"backups-restore", []string{"backups", "restore", "bk-1", "--json", "--core-url", mockCore.URL}},
	}

	// 1. Full success -> exit 0, valid JSON stdout.
	nextOutcome = client.ApplyOutcome{Action: "apply", HostsCommitted: true, Success: true, EntryCount: 1, Flush: client.FlushResult{Status: "ok"}}
	for _, tc := range outcomeCmds {
		var code int
		stdout, stderr := captureStdoutAndStderr(t, func() { code = run(tc.args) })
		if code != 0 || strings.TrimSpace(stderr) != "" {
			t.Fatalf("%s success: code=%d stderr=%q", tc.name, code, stderr)
		}
		var dec client.ApplyOutcome
		if err := json.Unmarshal([]byte(stdout), &dec); err != nil {
			t.Fatalf("%s success: invalid JSON stdout: %v (%q)", tc.name, err, stdout)
		}
	}

	// 2. Uncommitted failure -> exit 1, JSON stdout preserved, details surfaced on stderr.
	nextOutcome = client.ApplyOutcome{
		Action:         "apply",
		HostsCommitted: false,
		Success:        false,
		Warnings:       []string{"hosts permission denied"},
		StateError:     "state skipped",
		Flush:          client.FlushResult{Status: "failed", Error: "dns offline"},
	}
	for _, tc := range outcomeCmds {
		var code int
		stdout, stderr := captureStdoutAndStderr(t, func() { code = run(tc.args) })
		if code != 1 {
			t.Fatalf("%s uncommitted failure: got code=%d, want 1", tc.name, code)
		}
		var dec client.ApplyOutcome
		if err := json.Unmarshal([]byte(stdout), &dec); err != nil || dec.HostsCommitted {
			t.Fatalf("%s uncommitted failure: invalid JSON stdout: err=%v stdout=%q", tc.name, err, stdout)
		}
		for _, want := range []string{"hosts permission denied", "state skipped", "dns offline"} {
			if !strings.Contains(stderr, want) {
				t.Fatalf("%s uncommitted failure: stderr %q missing %q", tc.name, stderr, want)
			}
		}
	}

	// Non-JSON hosts set-raw / add must NOT claim success on stdout when HostsCommitted=false.
	var code int
	stdout, stderr := captureStdoutAndStderr(t, func() {
		code = run([]string{"hosts", "set-raw", "--file", hostsFile, "--core-url", mockCore.URL})
	})
	if code != 1 || strings.Contains(stdout, "Saved raw hosts") || !strings.Contains(stderr, "hosts permission denied") {
		t.Fatalf("hosts set-raw text failure: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	stdout, stderr = captureStdoutAndStderr(t, func() {
		code = run([]string{"hosts", "add", "104.16.0.1", "example.com", "--core-url", mockCore.URL})
	})
	if code != 1 || strings.Contains(stdout, "Added manual hosts entry") || !strings.Contains(stderr, "hosts permission denied") {
		t.Fatalf("hosts add text failure: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	// 3. Partial failure (HostsCommitted=true, Success=false) -> exit 1, JSON stdout preserved, details on stderr.
	nextOutcome = client.ApplyOutcome{
		Action:         "apply",
		HostsCommitted: true,
		PartialSuccess: true,
		Success:        false,
		Warnings:       []string{"partial warning"},
		StateError:     "state.json read-only",
		Flush:          client.FlushResult{Status: "failed", Error: "flush timeout"},
	}
	for _, tc := range outcomeCmds {
		stdout, stderr = captureStdoutAndStderr(t, func() { code = run(tc.args) })
		if code != 1 {
			t.Fatalf("%s partial failure: got code=%d, want 1", tc.name, code)
		}
		var dec client.ApplyOutcome
		if err := json.Unmarshal([]byte(stdout), &dec); err != nil || !dec.HostsCommitted || dec.Success {
			t.Fatalf("%s partial failure: invalid JSON stdout: err=%v stdout=%q", tc.name, err, stdout)
		}
		for _, want := range []string{"partial warning", "state.json read-only", "flush timeout"} {
			if !strings.Contains(stderr, want) {
				t.Fatalf("%s partial failure: stderr %q missing %q", tc.name, stderr, want)
			}
		}
	}

	// 4. sub sync and sub sync-all preserve JSON stdout and exit 1 on Error or failed nested ApplyOutcome.
	nextSubSync = client.SubscriptionSyncResult{SubscriptionID: "s1", Error: "upstream 502"}
	stdout, stderr = captureStdoutAndStderr(t, func() {
		code = run([]string{"sub", "sync", "--json", "s1", "--core-url", mockCore.URL})
	})
	if code != 1 || !strings.Contains(stderr, "upstream 502") {
		t.Fatalf("sub sync error: code=%d stderr=%q", code, stderr)
	}
	var syncDec client.SubscriptionSyncResult
	if err := json.Unmarshal([]byte(stdout), &syncDec); err != nil || syncDec.Error != "upstream 502" {
		t.Fatalf("sub sync error: invalid JSON stdout: err=%v stdout=%q", err, stdout)
	}

	failedApply := nextOutcome
	nextSubSync = client.SubscriptionSyncResult{SubscriptionID: "s1", Changed: true, Applied: true, ApplyOutcome: &failedApply}
	stdout, stderr = captureStdoutAndStderr(t, func() {
		code = run([]string{"sub", "sync", "--apply", "--json", "s1", "--core-url", mockCore.URL})
	})
	if code != 1 || !strings.Contains(stderr, "flush timeout") {
		t.Fatalf("sub sync failed apply: code=%d stderr=%q", code, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &syncDec); err != nil || syncDec.SubscriptionID != "s1" {
		t.Fatalf("sub sync failed apply: invalid JSON stdout: err=%v stdout=%q", err, stdout)
	}

	nextSubSyncAll = []client.SubscriptionSyncResult{
		{SubscriptionID: "ok-sub", Changed: false},
		{SubscriptionID: "bad-sub", Error: "checksum mismatch"},
		{SubscriptionID: "partial-sub", Changed: true, ApplyOutcome: &failedApply},
	}
	stdout, stderr = captureStdoutAndStderr(t, func() {
		code = run([]string{"sub", "sync-all", "--apply", "--json", "--core-url", mockCore.URL})
	})
	if code != 1 || !strings.Contains(stderr, "checksum mismatch") || !strings.Contains(stderr, "state.json read-only") {
		t.Fatalf("sub sync-all mixed failure: code=%d stderr=%q", code, stderr)
	}
	var syncAllDec []client.SubscriptionSyncResult
	if err := json.Unmarshal([]byte(stdout), &syncAllDec); err != nil || len(syncAllDec) != 3 {
		t.Fatalf("sub sync-all mixed failure: invalid JSON stdout: err=%v stdout=%q", err, stdout)
	}

	okApply := client.ApplyOutcome{HostsCommitted: true, Success: true}
	nextSubSyncAll = []client.SubscriptionSyncResult{{SubscriptionID: "ok-sub", Changed: true, Applied: true, ApplyOutcome: &okApply}}
	_, stderr = captureStdoutAndStderr(t, func() {
		code = run([]string{"sub", "sync-all", "--apply", "--json", "--core-url", mockCore.URL})
	})
	if code != 0 || strings.TrimSpace(stderr) != "" {
		t.Fatalf("sub sync-all success: code=%d stderr=%q", code, stderr)
	}
}
