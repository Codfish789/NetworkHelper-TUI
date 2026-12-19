package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebUIPersistCorePatchPersistsWithoutRestartRequired(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "webui.json")
	var transitions []bool
	var currentPersist bool

	srv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		AllowLAN:    false,
		RequireAuth: true,
		ConfigPath:  cfgPath,
		OnPersistCoreChange: func(_ context.Context, enabled bool) error {
			transitions = append(transitions, enabled)
			currentPersist = enabled
			return nil
		},
		CorePersistStatusFn: func(_ context.Context) *CorePersistStatus {
			mode := "session"
			if currentPersist {
				mode = "detached"
			}
			return &CorePersistStatus{
				Enabled:       currentPersist,
				Active:        currentPersist,
				EffectiveMode: mode,
			}
		},
	})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start WebUI: %v", err)
	}
	defer srv.Stop()

	parts := strings.SplitN(launchURL, "#token=", 2)
	if len(parts) != 2 {
		t.Fatalf("expected token in launch URL %q", launchURL)
	}
	baseURL := strings.TrimRight(parts[0], "/")
	token := parts[1]

	// 1. GET /webui/config includes default persistCore=false and live corePersistence status.
	req, _ := http.NewRequest(http.MethodGet, baseURL+"/webui/config", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /webui/config: %v", err)
	}
	var pub PublicConfig
	if err := json.NewDecoder(resp.Body).Decode(&pub); err != nil {
		t.Fatalf("decode GET /webui/config: %v", err)
	}
	_ = resp.Body.Close()
	if pub.PersistCore || pub.CorePersistence == nil || pub.CorePersistence.EffectiveMode != "session" {
		t.Fatalf("unexpected initial config: %+v", pub)
	}

	// 2. PATCH /webui/config {persistCore: true} persists to webui.json, triggers live transition, and does NOT set restartRequired.
	patchReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", bytes.NewBufferString(`{"persistCore":true}`))
	patchReq.Header.Set("Authorization", "Bearer "+token)
	patchReq.Header.Set("Content-Type", "application/json")
	patchReq.Header.Set("X-NH-Control", "1")
	patchResp, err := http.DefaultClient.Do(patchReq)
	if err != nil {
		t.Fatalf("PATCH /webui/config: %v", err)
	}
	if patchResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", patchResp.StatusCode)
	}
	var updated PublicConfig
	if err := json.NewDecoder(patchResp.Body).Decode(&updated); err != nil {
		t.Fatalf("decode PATCH /webui/config: %v", err)
	}
	_ = patchResp.Body.Close()

	if !updated.PersistCore {
		t.Fatalf("expected persistCore=true after PATCH, got %+v", updated)
	}
	if updated.RestartRequired {
		t.Fatalf("toggling persistCore must NOT mark WebUI restartRequired: %+v", updated)
	}
	if updated.CorePersistence == nil || !updated.CorePersistence.Active || updated.CorePersistence.EffectiveMode != "detached" {
		t.Fatalf("expected live detached persistence status, got %+v", updated.CorePersistence)
	}
	if len(transitions) != 1 || !transitions[0] {
		t.Fatalf("expected OnPersistCoreChange([true]), got %v", transitions)
	}

	// 3. Reloading webui.json from disk confirms persistCore=true was durably persisted.
	reloaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !reloaded.PersistCore {
		t.Fatalf("expected reloaded webui.json to have PersistCore=true, got %+v", reloaded)
	}
}
