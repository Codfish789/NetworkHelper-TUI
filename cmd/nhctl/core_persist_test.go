package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

func TestCorePersistCLIToggleAndJSONStatus(t *testing.T) {
	dir := t.TempDir()
	// Capture stdout from run() while toggling persistCore on and off against an isolated data-dir.
	origStdout := os.Stdout
	defer func() { os.Stdout = origStdout }()

	runCapture := func(args ...string) (int, string) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatalf("pipe: %v", err)
		}
		os.Stdout = w
		code := run(args)
		_ = w.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r)
		_ = r.Close()
		os.Stdout = origStdout
		return code, buf.String()
	}

	// 1. Initial status is false.
	code, out := runCapture("--data-dir", dir, "--core-url", "http://127.0.0.1:1", "--json", "core", "persist", "status")
	if code != 0 {
		t.Fatalf("core persist status failed: code=%d out=%s", code, out)
	}
	var st struct {
		PersistCore bool `json:"persistCore"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("decode status json %q: %v", out, err)
	}
	if st.PersistCore {
		t.Fatalf("expected initial persistCore=false, got true")
	}

	// 2. Enable via `nhctl core persist on` -> persists to webui.json.
	code, out = runCapture("--data-dir", dir, "--core-url", "http://127.0.0.1:1", "--json", "core", "persist", "on")
	if code != 0 {
		t.Fatalf("core persist on failed: code=%d out=%s", code, out)
	}
	cfg, err := webui.LoadConfig(filepath.Join(dir, "webui.json"))
	if err != nil || !cfg.PersistCore {
		t.Fatalf("expected webui.json PersistCore=true, got cfg=%+v err=%v", cfg, err)
	}

	// 3. Disable via `nhctl core persist off` -> persists false to webui.json.
	code, out = runCapture("--data-dir", dir, "--core-url", "http://127.0.0.1:1", "--json", "core", "persist", "off")
	if code != 0 {
		t.Fatalf("core persist off failed: code=%d out=%s", code, out)
	}
	cfg, err = webui.LoadConfig(filepath.Join(dir, "webui.json"))
	if err != nil || cfg.PersistCore {
		t.Fatalf("expected webui.json PersistCore=false, got cfg=%+v err=%v", cfg, err)
	}
}
