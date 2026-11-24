package webui

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
)

func TestWebUIDefaultLoopbackNoAuthAndSecurityGuards(t *testing.T) {
	const coreSecret = "core-secret-xyz"
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+coreSecret {
			http.Error(w, "unauthorized core", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/jobs/probe" {
			_, _ = io.WriteString(w, `{"jobId":"j-1","status":"running"}`)
			return
		}
		_, _ = io.WriteString(w, `{"version":"1.0.0","protocolVersion":"1.0"}`)
	}))
	defer coreMock.Close()

	// Verify non-loopback listen is rejected when AllowLAN is false (default).
	badSrv := NewServer(Options{Listen: "0.0.0.0:0", Client: client.New(client.Config{HTTPURL: coreMock.URL, Secret: coreSecret})})
	if _, err := badSrv.Start(); err == nil {
		_ = badSrv.Stop()
		t.Fatalf("expected non-loopback WebUI bind to be rejected by default")
	}

	// Default configuration: 127.0.0.1 only, NO token auth required.
	cli := client.New(client.Config{HTTPURL: coreMock.URL, Secret: coreSecret})
	srv := NewServer(Options{Listen: "127.0.0.1:0", Client: cli})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start WebUI failed: %v", err)
	}
	defer srv.Stop()

	if strings.Contains(launchURL, "#token=") {
		t.Fatalf("default WebUI must NOT require/embed session token in launch URL, got %q", launchURL)
	}
	baseURL := strings.TrimRight(launchURL, "/")

	// 1. Static SPA serves cleanly with strict CSP and security headers.
	resp, err := http.Get(baseURL + "/")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("static index failed: resp=%v err=%v", resp, err)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	_ = resp.Body.Close()
	if !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("expected strict CSP header, got %q", csp)
	}

	// 2. /webui/config reports authActive=false, allowLan=false by default.
	cfgResp, err := http.Get(baseURL + "/webui/config")
	if err != nil || cfgResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /webui/config failed: resp=%v err=%v", cfgResp, err)
	}
	var pub PublicConfig
	_ = json.NewDecoder(cfgResp.Body).Decode(&pub)
	_ = cfgResp.Body.Close()
	if pub.AuthActive || pub.RequireAuth || pub.AllowLAN {
		t.Fatalf("unexpected default PublicConfig: %+v", pub)
	}

	// 3. /api/v1/info succeeds WITHOUT any WebUI Authorization header and injects Core's secret server-side!
	resp2, err := http.Get(baseURL + "/api/v1/info")
	if err != nil || resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected default no-auth /api/v1/info to succeed, got %v err=%v", resp2, err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if !strings.Contains(string(body2), `"protocolVersion":"1.0"`) {
		t.Fatalf("unexpected proxied response: %s", string(body2))
	}

	// 4. Cross-origin AND other-localhost-port origins must be rejected (403).
	for _, badOrigin := range []string{"http://evil.example", "http://127.0.0.1:9999", "http://localhost:8080"} {
		req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/info", nil)
		req.Header.Set("Origin", badOrigin)
		r, rerr := http.DefaultClient.Do(req)
		if rerr != nil {
			t.Fatalf("request failed: %v", rerr)
		}
		_ = r.Body.Close()
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for Origin %q, got %d", badOrigin, r.StatusCode)
		}
	}

	// 5. Same-host Origin is allowed.
	sameReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/info", nil)
	sameReq.Header.Set("Origin", baseURL)
	sameResp, err := http.DefaultClient.Do(sameReq)
	if err != nil || sameResp.StatusCode != http.StatusOK {
		t.Fatalf("expected same-host Origin %q to succeed, got %v err=%v", baseURL, sameResp, err)
	}
	_ = sameResp.Body.Close()

	// 6. Mutating POST without X-NH-Control is rejected (403); with header succeeds (200).
	postNoHdr, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/jobs/probe", strings.NewReader(`{}`))
	rNoHdr, _ := http.DefaultClient.Do(postNoHdr)
	_ = rNoHdr.Body.Close()
	if rNoHdr.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for POST without X-NH-Control, got %d", rNoHdr.StatusCode)
	}

	postOk, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/jobs/probe", strings.NewReader(`{}`))
	postOk.Header.Set("X-NH-Control", "1")
	rOk, _ := http.DefaultClient.Do(postOk)
	_ = rOk.Body.Close()
	if rOk.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for POST with X-NH-Control, got %d", rOk.StatusCode)
	}

	// 7. DNS-rebinding Host header is rejected (403).
	rebindReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/info", nil)
	rebindReq.Host = "attacker.example:35567"
	rRebind, _ := http.DefaultClient.Do(rebindReq)
	_ = rRebind.Body.Close()
	if rRebind.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host header, got %d", rRebind.StatusCode)
	}
}

func TestWebUIOptionalTokenAuthAndSSETicket(t *testing.T) {
	const coreSecret = "core-secret-abc"
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+coreSecret {
			http.Error(w, "unauthorized core", http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("ticket") != "" || r.URL.Query().Get("token") != "" {
			http.Error(w, "webui auth query params leaked to core", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer coreMock.Close()

	cli := client.New(client.Config{HTTPURL: coreMock.URL, Secret: coreSecret})
	srv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: true,
		Client:      cli,
	})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start WebUI with auth failed: %v", err)
	}
	defer srv.Stop()

	parts := strings.Split(launchURL, "#token=")
	if len(parts) != 2 || parts[1] == "" {
		t.Fatalf("expected ephemeral #token= in launch URL when RequireAuth=true and Token empty, got %q", launchURL)
	}
	baseURL, tok := strings.TrimRight(parts[0], "/"), parts[1]

	// 1. Unauthenticated /api/v1/info returns 401.
	rUnauth, _ := http.Get(baseURL + "/api/v1/info")
	_ = rUnauth.Body.Close()
	if rUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without Bearer token, got %d", rUnauth.StatusCode)
	}

	// 2. Authenticated /api/v1/info succeeds.
	req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/info", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rAuth, _ := http.DefaultClient.Do(req)
	_ = rAuth.Body.Close()
	if rAuth.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with Bearer token, got %d", rAuth.StatusCode)
	}

	// 3. Legacy ?token= on /api/v1/events must be rejected (401).
	rLegacy, _ := http.Get(baseURL + "/api/v1/events?token=" + tok)
	_ = rLegacy.Body.Close()
	if rLegacy.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for legacy ?token= on SSE, got %d", rLegacy.StatusCode)
	}

	// 4. Single-use SSE ticket works once and strips ticket before proxying to Core.
	tReq, _ := http.NewRequest(http.MethodPost, baseURL+"/webui/sse-ticket", strings.NewReader(`{}`))
	tReq.Header.Set("Authorization", "Bearer "+tok)
	tReq.Header.Set("X-NH-Control", "1")
	tResp, err := http.DefaultClient.Do(tReq)
	if err != nil || tResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /webui/sse-ticket failed: resp=%v err=%v", tResp, err)
	}
	var ticketPayload struct {
		Ticket string `json:"ticket"`
	}
	_ = json.NewDecoder(tResp.Body).Decode(&ticketPayload)
	_ = tResp.Body.Close()
	if ticketPayload.Ticket == "" {
		t.Fatalf("empty SSE ticket returned")
	}

	sse1, _ := http.Get(baseURL + "/api/v1/events?ticket=" + ticketPayload.Ticket)
	_ = sse1.Body.Close()
	if sse1.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for first SSE ticket use, got %d", sse1.StatusCode)
	}
	sse2, _ := http.Get(baseURL + "/api/v1/events?ticket=" + ticketPayload.Ticket)
	_ = sse2.Body.Close()
	if sse2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when reusing single-use SSE ticket, got %d", sse2.StatusCode)
	}
}

func TestWebUICustomizableConfigPersistenceAndStaticToken(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "webui.json")
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}))
	defer coreMock.Close()

	srv := NewServer(Options{
		Listen:     "127.0.0.1:0",
		ConfigPath: cfgPath,
		Client:     client.New(client.Config{HTTPURL: coreMock.URL}),
	})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	baseURL := strings.TrimRight(launchURL, "/")

	// Customize listen, allowLan, requireAuth, and static token via PATCH /webui/config.
	patchBody := bytes.NewBufferString(`{"listen":"0.0.0.0:35599","allowLan":true,"requireAuth":true,"token":"my-custom-static-token"}`)
	req, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", patchBody)
	req.Header.Set("X-NH-Control", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /webui/config failed: resp=%v err=%v", resp, err)
	}
	rawResp, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(string(rawResp), "my-custom-static-token") {
		t.Fatalf("raw token must never be echoed in PublicConfig response: %s", string(rawResp))
	}
	var pub PublicConfig
	_ = json.Unmarshal(rawResp, &pub)
	if !pub.AllowLAN || !pub.RequireAuth || !pub.TokenConfigured || !pub.RestartRequired {
		t.Fatalf("unexpected updated PublicConfig: %+v", pub)
	}
	_ = srv.Stop()

	// Reload persisted config from disk and confirm all custom fields survived.
	loaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if loaded.Listen != "0.0.0.0:35599" || !loaded.AllowLAN || !loaded.RequireAuth || loaded.Token != "my-custom-static-token" {
		t.Fatalf("unexpected persisted config: %+v", loaded)
	}

	// Starting with a configured static token does not leak the token in the launch URL.
	srv2 := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: true,
		Token:       loaded.Token,
		Client:      client.New(client.Config{HTTPURL: coreMock.URL}),
	})
	u2, err := srv2.Start()
	if err != nil {
		t.Fatalf("Start with static token failed: %v", err)
	}
	defer srv2.Stop()
	if strings.Contains(u2, "my-custom-static-token") {
		t.Fatalf("static token must not be printed in launch URL: %s", u2)
	}
}

func TestWebUIDynamicClientProviderPicksUpCoreRestart(t *testing.T) {
	var activeSecret atomic.Value
	activeSecret.Store("secret-v1")

	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := activeSecret.Load().(string)
		if r.Header.Get("Authorization") != "Bearer "+want {
			http.Error(w, "stale secret", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"secretVersion":"`+want+`"}`)
	}))
	defer coreMock.Close()

	var currentCli atomic.Pointer[client.Client]
	currentCli.Store(client.New(client.Config{HTTPURL: coreMock.URL, Secret: "secret-v1"}))

	srv := NewServer(Options{
		Listen:         "127.0.0.1:0",
		ClientProvider: func() *client.Client { return currentCli.Load() },
	})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer srv.Stop()
	baseURL := strings.TrimRight(launchURL, "/")

	// Request 1 uses secret-v1.
	r1, err := http.Get(baseURL + "/api/v1/info")
	if err != nil || r1.StatusCode != http.StatusOK {
		t.Fatalf("v1 request failed: %v err=%v", r1, err)
	}
	_ = r1.Body.Close()

	// Simulate Core restart rotating its Bearer secret to secret-v2 and TUI refreshing its client.
	activeSecret.Store("secret-v2")
	currentCli.Store(client.New(client.Config{HTTPURL: coreMock.URL, Secret: "secret-v2"}))

	r2, err := http.Get(baseURL + "/api/v1/info")
	if err != nil || r2.StatusCode != http.StatusOK {
		t.Fatalf("v2 request after client swap failed: %v err=%v", r2, err)
	}
	body2, _ := io.ReadAll(r2.Body)
	_ = r2.Body.Close()
	if !strings.Contains(string(body2), "secret-v2") {
		t.Fatalf("expected secret-v2 response, got %s", string(body2))
	}
}
