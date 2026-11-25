package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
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
	// New(Options{}) with nil Client/ClientProvider must not panic when quitting cleanly.
	var out bytes.Buffer
	app := New(Options{
		In:          strings.NewReader("q\n"),
		Out:         &out,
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
