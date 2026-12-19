package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

func TestTUICoreMenuTogglesPersistCoreAndSavesConfig(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				Info: client.CoreInfo{Version: "1.5.1", Mode: "user", OS: "linux", Arch: "amd64"},
			})
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "webui.json")
	var transitions []bool
	var out bytes.Buffer

	app := New(Options{
		In:              strings.NewReader("0\n5\nq\n"),
		Out:             &out,
		Client:          client.New(client.Config{HTTPURL: srv.URL}),
		Lang:            i18n.EN,
		WebUIConfigPath: cfgPath,
		OnPersistCoreChange: func(_ context.Context, enabled bool) error {
			transitions = append(transitions, enabled)
			return nil
		},
		CorePersistStatusFn: func(_ context.Context) *webui.CorePersistStatus {
			enabled := len(transitions) > 0 && transitions[len(transitions)-1]
			mode := "session"
			if enabled {
				mode = "detached"
			}
			return &webui.CorePersistStatus{Enabled: enabled, Active: enabled, EffectiveMode: mode}
		},
	})

	if err := app.Run(context.Background()); err != nil {
		t.Fatalf("App.Run: %v", err)
	}
	if len(transitions) != 1 || !transitions[0] {
		t.Fatalf("expected OnPersistCoreChange([true]), got %v (output=%s)", transitions, out.String())
	}
	saved, err := webui.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !saved.PersistCore {
		t.Fatalf("expected persisted webui.json to have PersistCore=true, got %+v", saved)
	}
	if !strings.Contains(out.String(), "Persist NetworkHelper-Core enabled") {
		t.Fatalf("expected confirmation message in TUI output, got:\n%s", out.String())
	}
}
