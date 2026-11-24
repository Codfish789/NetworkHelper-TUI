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
