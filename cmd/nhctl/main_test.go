package main

import (
	"os"
	"path/filepath"
	"testing"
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
	if err := os.WriteFile(filepath.Join(dir, "webui.json"), []byte(`{"require_auth": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"webui", "--data-dir", dir}); code != 2 {
		t.Fatalf("expected exit 2 on corrupt webui.json, got %d", code)
	}

	// 2. --webui-token-file without --webui-auth or with --webui-auth=false must fail closed (exit 2).
	tokDir := t.TempDir()
	tokPath := filepath.Join(tokDir, "webui.token")
	if err := os.WriteFile(tokPath, []byte("strong-webui-token-123456\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"webui", "--data-dir", tokDir, "--webui-token-file", tokPath}); code != 2 {
		t.Fatalf("expected exit 2 when --webui-token-file is passed without --webui-auth, got %d", code)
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
