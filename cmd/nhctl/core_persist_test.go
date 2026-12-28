package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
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

func TestCorePersistCLIFailedLaunchDoesNotCommit(t *testing.T) {
	dir := t.TempDir()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer mock.Close()
	prov := client.NewProvider(client.Config{HTTPURL: mock.URL})
	defer prov.Close()
	g := globalOpts{dataDir: dir, coreBin: filepath.Join(dir, "missing-core")}
	for attempt := 1; attempt <= 2; attempt++ {
		if code := runCorePersistCommand(context.Background(), prov, g, []string{"on"}); code != 1 {
			t.Fatalf("attempt %d: CLI exit code %d", attempt, code)
		}
		cfg, err := webui.LoadConfig(filepath.Join(dir, "webui.json"))
		if err != nil || cfg.PersistCore {
			t.Fatalf("attempt %d persisted failed launch, cfg=%+v err=%v", attempt, cfg, err)
		}
	}
}
