package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/updater"
)

func TestPhase2WebUIAutoCheckUpdatesConfigPersistence(t *testing.T) {
	def := DefaultConfig()
	if !def.AutoCheckUpdatesEnabled() {
		t.Fatalf("DefaultConfig().AutoCheckUpdatesEnabled() must default to true")
	}

	cfgPath := filepath.Join(t.TempDir(), "webui.json")
	token := "0123456789abcdef0123456789abcdef"
	srv := NewServer(Options{
		Listen:      "127.0.0.1:35567",
		RequireAuth: true,
		Token:       token,
		ConfigPath:  cfgPath,
	})
	h, err := srv.buildHandler(srv.savedCfg, token)
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}

	// GET /webui/config returns autoCheckUpdates: true by default.
	reqGet := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/webui/config", nil)
	reqGet.RemoteAddr = "127.0.0.1:40001"
	reqGet.Host = "127.0.0.1:35567"
	reqGet.Header.Set("Authorization", "Bearer "+token)
	recGet := httptest.NewRecorder()
	h.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET /webui/config status = %d, body = %s", recGet.Code, recGet.Body.String())
	}
	var pub PublicConfig
	if err := json.Unmarshal(recGet.Body.Bytes(), &pub); err != nil {
		t.Fatalf("decode PublicConfig: %v", err)
	}
	if !pub.AutoCheckUpdates {
		t.Fatalf("expected autoCheckUpdates=true initially")
	}

	// PATCH /webui/config with autoCheckUpdates=false persists to disk and updates live config.
	reqPatch := httptest.NewRequest(http.MethodPatch, "http://127.0.0.1:35567/webui/config", bytes.NewBufferString(`{"autoCheckUpdates":false}`))
	reqPatch.RemoteAddr = "127.0.0.1:40002"
	reqPatch.Host = "127.0.0.1:35567"
	reqPatch.Header.Set("Origin", "http://127.0.0.1:35567")
	reqPatch.Header.Set("X-NH-Control", "1")
	reqPatch.Header.Set("Authorization", "Bearer "+token)
	recPatch := httptest.NewRecorder()
	h.ServeHTTP(recPatch, reqPatch)
	if recPatch.Code != http.StatusOK {
		t.Fatalf("PATCH /webui/config status = %d, body = %s", recPatch.Code, recPatch.Body.String())
	}
	if err := json.Unmarshal(recPatch.Body.Bytes(), &pub); err != nil {
		t.Fatalf("decode PATCH response: %v", err)
	}
	if pub.AutoCheckUpdates {
		t.Fatalf("expected autoCheckUpdates=false after PATCH")
	}

	loaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.AutoCheckUpdatesEnabled() {
		t.Fatalf("expected persisted config autoCheckUpdates=false")
	}
}

func TestPhase2WebUIUpdateApplyAuthGuardsAndTargets(t *testing.T) {
	// 1. Unauthenticated WebUI MUST reject POST /webui/update/apply with 403 FORBIDDEN_UNAUTH_CHANGE.
	unauthSrv := NewServer(Options{
		Listen:      "127.0.0.1:35567",
		RequireAuth: false,
	})
	hUnauth, err := unauthSrv.buildHandler(unauthSrv.savedCfg, "")
	if err != nil {
		t.Fatalf("buildHandler(unauth): %v", err)
	}
	reqUnauth := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:35567/webui/update/apply", bytes.NewBufferString(`{"target":"tui"}`))
	reqUnauth.RemoteAddr = "127.0.0.1:40010"
	reqUnauth.Host = "127.0.0.1:35567"
	reqUnauth.Header.Set("Origin", "http://127.0.0.1:35567")
	reqUnauth.Header.Set("X-NH-Control", "1")
	recUnauth := httptest.NewRecorder()
	hUnauth.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusForbidden || !strings.Contains(recUnauth.Body.String(), "FORBIDDEN_UNAUTH_CHANGE") {
		t.Fatalf("expected 403 FORBIDDEN_UNAUTH_CHANGE when RequireAuth=false, got %d: %s", recUnauth.Code, recUnauth.Body.String())
	}

	// 2. Authenticated WebUI tests: invalid target, tui apply, and core apply (with service stop/start).
	token := "fedcba9876543210fedcba9876543210"
	tmpDir := t.TempDir()
	fakeCoreBin := filepath.Join(tmpDir, "networkhelper-core")
	if err := os.WriteFile(fakeCoreBin, []byte("old-core-binary"), 0o755); err != nil {
		t.Fatalf("write fake core bin: %v", err)
	}

	var tuiApplied, coreApplied, svcStopped, svcStarted bool
	srv := NewServer(Options{
		Listen:      "127.0.0.1:35567",
		RequireAuth: true,
		Token:       token,
		CoreBinary:  fakeCoreBin,
	})
	srv.updateCheckFn = func(context.Context) (updater.CheckResult, error) {
		return updater.CheckResult{
			CurrentVersion:  "1.6.1",
			LatestVersion:   "1.6.2",
			UpdateAvailable: true,
		}, nil
	}
	srv.updateApplyFn = func(_ context.Context, check updater.CheckResult, _ updater.ApplyOptions) (updater.ApplyResult, error) {
		tuiApplied = true
		return updater.ApplyResult{
			PreviousVersion:   check.CurrentVersion,
			UpdatedVersion:    check.LatestVersion,
			Updated:           true,
			SHA256:            strings.Repeat("a", 64),
			SignatureVerified: true,
			Message:           "updated nhctl v1.6.1 -> v1.6.2",
		}, nil
	}
	srv.coreFindBinaryFn = func(string) (string, error) { return fakeCoreBin, nil }
	srv.coreFindSvcBinaryFn = func(string) (string, error) { return fakeCoreBin, nil }
	srv.coreVersionCmdFn = func(context.Context, string) ([]byte, error) {
		return []byte("networkhelper-core 1.5.4 (linux/arm64)\n"), nil
	}
	srv.coreStatusServiceFn = func(context.Context) coremgr.ServiceStatus {
		return coremgr.ServiceStatus{Installed: true, Running: true}
	}
	srv.coreStopServiceFn = func(context.Context) error {
		svcStopped = true
		return nil
	}
	srv.coreStartServiceFn = func(context.Context) error {
		svcStarted = true
		return nil
	}
	srv.coreUpdateCheckFn = func(_ context.Context, cur string) (updater.CheckResult, error) {
		return updater.CheckResult{
			CurrentVersion:  cur,
			LatestVersion:   "1.5.5",
			UpdateAvailable: true,
		}, nil
	}
	srv.coreUpdateApplyFn = func(ctx context.Context, check updater.CheckResult, opts updater.ApplyOptions) (updater.ApplyResult, error) {
		if opts.BeforeReplace != nil {
			if err := opts.BeforeReplace(ctx); err != nil {
				return updater.ApplyResult{}, err
			}
		}
		coreApplied = true
		return updater.ApplyResult{
			PreviousVersion:   check.CurrentVersion,
			UpdatedVersion:    check.LatestVersion,
			Updated:           true,
			SHA256:            strings.Repeat("b", 64),
			SignatureVerified: true,
			Message:           "updated networkhelper-core v1.5.4 -> v1.5.5",
		}, nil
	}

	h, err := srv.buildHandler(srv.savedCfg, token)
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}

	doApply := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:35567/webui/update/apply", bytes.NewBufferString(body))
		req.RemoteAddr = "127.0.0.1:40011"
		req.Host = "127.0.0.1:35567"
		req.Header.Set("Origin", "http://127.0.0.1:35567")
		req.Header.Set("X-NH-Control", "1")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Invalid target -> 400
	if rec := doApply(`{"target":"unknown"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 INVALID_TARGET, got %d: %s", rec.Code, rec.Body.String())
	}

	// Apply TUI update -> 200
	recTui := doApply(`{"target":"tui"}`)
	if recTui.Code != http.StatusOK {
		t.Fatalf("tui apply status = %d, body = %s", recTui.Code, recTui.Body.String())
	}
	var tuiResp updateApplyResponse
	if err := json.Unmarshal(recTui.Body.Bytes(), &tuiResp); err != nil {
		t.Fatalf("decode tuiResp: %v", err)
	}
	if !tuiApplied || !tuiResp.Updated || !tuiResp.RestartRequired || tuiResp.NewVersion != "1.6.2" {
		t.Fatalf("unexpected tuiResp: %+v (tuiApplied=%v)", tuiResp, tuiApplied)
	}

	// Apply Core update -> stops service, applies, restarts service -> 200
	recCore := doApply(`{"target":"core"}`)
	if recCore.Code != http.StatusOK {
		t.Fatalf("core apply status = %d, body = %s", recCore.Code, recCore.Body.String())
	}
	var coreResp updateApplyResponse
	if err := json.Unmarshal(recCore.Body.Bytes(), &coreResp); err != nil {
		t.Fatalf("decode coreResp: %v", err)
	}
	if !coreApplied || !svcStopped || !svcStarted || !coreResp.Updated || coreResp.NewVersion != "1.5.5" {
		t.Fatalf("unexpected coreResp: %+v (applied=%v stopped=%v started=%v)", coreResp, coreApplied, svcStopped, svcStarted)
	}
}
