package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo"
	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/updater"
)

func TestWebUIDefaultLoopbackNoAuthAndSecurityGuards(t *testing.T) {
	// DefaultConfig() requires Bearer token authentication on loopback by default.
	defCfg := DefaultConfig()
	if !defCfg.RequireAuth || defCfg.AllowLAN || defCfg.Listen != DefaultListen {
		t.Fatalf("unexpected DefaultConfig(): %+v", defCfg)
	}

	const coreSecret = "core-secret-xyz"
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+coreSecret {
			http.Error(w, "unauthorized core", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/jobs/probe" {
			_, _ = io.WriteString(w, `{"jobId":"j-1","status":"running"}`)
			return
		}
		_, _ = io.WriteString(w, `{"version":"1.1.0","protocolVersion":"1.0"}`)
	}))
	defer coreMock.Close()

	// Verify non-loopback listen is rejected when AllowLAN is false (default).
	badSrv := NewServer(Options{Listen: "0.0.0.0:0", Client: client.New(client.Config{HTTPURL: coreMock.URL, Secret: coreSecret})})
	if _, err := badSrv.Start(); err == nil {
		_ = badSrv.Stop()
		t.Fatalf("expected non-loopback WebUI bind to be rejected by default")
	}

	// Verify AllowLAN=true without RequireAuth=true is rejected.
	badLAN := NewServer(Options{Listen: "0.0.0.0:0", AllowLAN: true, RequireAuth: false, Client: client.New(client.Config{HTTPURL: coreMock.URL, Secret: coreSecret})})
	if _, err := badLAN.Start(); err == nil {
		_ = badLAN.Stop()
		t.Fatalf("expected AllowLAN without RequireAuth to be rejected")
	}

	// Verify short static token (<16 chars) is rejected.
	badTok := NewServer(Options{Listen: "127.0.0.1:0", RequireAuth: true, Token: "short", Client: client.New(client.Config{HTTPURL: coreMock.URL, Secret: coreSecret})})
	if _, err := badTok.Start(); err == nil {
		_ = badTok.Stop()
		t.Fatalf("expected short static token to be rejected")
	}

	// Verify bad TLS paths fail fast synchronously in Start().
	badTLS := NewServer(Options{
		Listen:      "127.0.0.1:0",
		TLSCertFile: filepath.Join(t.TempDir(), "missing-cert.pem"),
		TLSKeyFile:  filepath.Join(t.TempDir(), "missing-key.pem"),
		Client:      client.New(client.Config{HTTPURL: coreMock.URL, Secret: coreSecret}),
	})
	if _, err := badTLS.Start(); err == nil {
		_ = badTLS.Stop()
		t.Fatalf("expected missing TLS keypair to fail synchronously in Start()")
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

	// 2. /webui/config reports authActive=false, allowLan=false by default and sets Cache-Control: no-store.
	cfgResp, err := http.Get(baseURL + "/webui/config")
	if err != nil || cfgResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /webui/config failed: resp=%v err=%v", cfgResp, err)
	}
	if cfgResp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on /webui/config, got %q", cfgResp.Header.Get("Cache-Control"))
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
	if resp2.Header.Get("Cache-Control") != "no-store" || len(resp2.Header.Values("Cache-Control")) != 1 {
		t.Fatalf("expected single Cache-Control: no-store on /api/v1/info, got %v", resp2.Header.Values("Cache-Control"))
	}
	if resp2.Header.Get("X-Content-Type-Options") != "nosniff" || len(resp2.Header.Values("X-Content-Type-Options")) != 1 {
		t.Fatalf("expected single X-Content-Type-Options: nosniff on /api/v1/info, got %v", resp2.Header.Values("X-Content-Type-Options"))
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

	// 6. Mutating POST without X-NH-Control is rejected (403); with cross-site Sec-Fetch-Site rejected (403); valid succeeds (200).
	postNoHdr, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/jobs/probe", strings.NewReader(`{}`))
	rNoHdr, _ := http.DefaultClient.Do(postNoHdr)
	_ = rNoHdr.Body.Close()
	if rNoHdr.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for POST without X-NH-Control, got %d", rNoHdr.StatusCode)
	}

	postCrossSite, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/jobs/probe", strings.NewReader(`{}`))
	postCrossSite.Header.Set("X-NH-Control", "1")
	postCrossSite.Header.Set("Sec-Fetch-Site", "cross-site")
	rCross, _ := http.DefaultClient.Do(postCrossSite)
	_ = rCross.Body.Close()
	if rCross.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site Sec-Fetch-Site POST, got %d", rCross.StatusCode)
	}

	postOk, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/jobs/probe", strings.NewReader(`{}`))
	postOk.Header.Set("X-NH-Control", "1")
	postOk.Header.Set("Sec-Fetch-Site", "same-origin")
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

func TestWebUIOptionalTokenAuthRedactionAndLANHostRewrite(t *testing.T) {
	const coreSecret = "core-secret-abc"
	var seenCoreHost atomic.Value
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenCoreHost.Store(r.Host)
		if r.Header.Get("Authorization") != "Bearer "+coreSecret {
			http.Error(w, "unauthorized core", http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("ticket") != "" || r.URL.Query().Get("token") != "" {
			http.Error(w, "webui auth query params leaked to core", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer coreMock.Close()

	cli := client.New(client.Config{HTTPURL: coreMock.URL, Secret: coreSecret})
	srv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		AllowLAN:    true,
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

	// 1. Unauthenticated GET /webui/config returns minimal redacted response (no listen/TLS paths).
	rCfgUnauth, err := http.Get(baseURL + "/webui/config")
	if err != nil || rCfgUnauth.StatusCode != http.StatusOK {
		t.Fatalf("GET /webui/config unauth failed: %v %v", rCfgUnauth, err)
	}
	var pubUnauth PublicConfig
	_ = json.NewDecoder(rCfgUnauth.Body).Decode(&pubUnauth)
	_ = rCfgUnauth.Body.Close()
	if !pubUnauth.AuthActive || !pubUnauth.RequireAuth || pubUnauth.Listen != "" || pubUnauth.AllowLAN {
		t.Fatalf("expected minimal redacted PublicConfig when unauthenticated, got %+v", pubUnauth)
	}

	// 2. Unauthenticated /api/v1/info returns 401.
	rUnauth, _ := http.Get(baseURL + "/api/v1/info")
	_ = rUnauth.Body.Close()
	if rUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without Bearer token, got %d", rUnauth.StatusCode)
	}

	// 3. Authenticated /api/v1/info with LAN Host header rewrites upstream Host to Core's loopback host!
	req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/info", nil)
	req.Host = "192.168.1.50:35567"
	req.Header.Set("Authorization", "Bearer "+tok)
	rAuth, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("authenticated LAN request failed: %v", err)
	}
	_ = rAuth.Body.Close()
	if rAuth.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with Bearer token in LAN mode, got %d", rAuth.StatusCode)
	}
	gotCoreHost, _ := seenCoreHost.Load().(string)
	if !strings.HasPrefix(gotCoreHost, "127.0.0.1:") {
		t.Fatalf("expected proxyToCore to rewrite Host to Core's loopback target, got %q", gotCoreHost)
	}

	// 4. Legacy ?token= on /api/v1/events must be rejected (401).
	rLegacy, _ := http.Get(baseURL + "/api/v1/events?token=" + tok)
	_ = rLegacy.Body.Close()
	if rLegacy.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for legacy ?token= on SSE, got %d", rLegacy.StatusCode)
	}

	// 5. Single-use SSE ticket works once and strips ticket before proxying to Core.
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

func TestWebUICustomizableConfigGuardrailsAndPersistence(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "webui.json")
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}))
	defer coreMock.Close()

	// Phase 1: Default unauthenticated server blocks enabling allowLan or TLS paths via HTTP PATCH,
	// while permitting enabling requireAuth + strong static token (>=16 chars).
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

	// Unauthenticated PATCH attempting allowLan=true must be rejected (403).
	lanReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", bytes.NewBufferString(`{"allowLan":true,"requireAuth":true}`))
	lanReq.Header.Set("X-NH-Control", "1")
	lanResp, err := http.DefaultClient.Do(lanReq)
	if err != nil {
		t.Fatalf("unauth LAN patch request error: %v", err)
	}
	_ = lanResp.Body.Close()
	if lanResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthenticated allowLan=true PATCH, got %d", lanResp.StatusCode)
	}

	// Unauthenticated PATCH attempting TLS file paths must be rejected (403).
	tlsReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", bytes.NewBufferString(`{"tlsCertFile":"/etc/cert.pem","tlsKeyFile":"/etc/key.pem"}`))
	tlsReq.Header.Set("X-NH-Control", "1")
	tlsResp, err := http.DefaultClient.Do(tlsReq)
	if err != nil {
		t.Fatalf("unauth TLS patch request error: %v", err)
	}
	_ = tlsResp.Body.Close()
	if tlsResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthenticated TLS path PATCH, got %d", tlsResp.StatusCode)
	}

	// Unauthenticated PATCH attempting to set a static token MUST be rejected (403).
	const staticTok = "my-custom-static-token-2026"
	badTokPatch := bytes.NewBufferString(`{"requireAuth":true,"token":"` + staticTok + `"}`)
	badTokReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", badTokPatch)
	badTokReq.Header.Set("X-NH-Control", "1")
	badTokResp, err := http.DefaultClient.Do(badTokReq)
	if err != nil {
		t.Fatalf("unauth static token patch error: %v", err)
	}
	_ = badTokResp.Body.Close()
	if badTokResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthenticated static token PATCH, got %d", badTokResp.StatusCode)
	}

	// Enabling requireAuth (ephemeral session token, no static token) over local loopback succeeds.
	authPatch := bytes.NewBufferString(`{"requireAuth":true}`)
	req, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", authPatch)
	req.Header.Set("X-NH-Control", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /webui/config (enable auth) failed: resp=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()
	_ = srv.Stop()

	// Phase 2: Restart with auth enabled (ephemeral token) -> authenticated PATCH can set static token + allowLan=true.
	loaded1, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig phase 1 failed: %v", err)
	}
	if !loaded1.RequireAuth || loaded1.Token != "" {
		t.Fatalf("unexpected phase 1 persisted config: %+v", loaded1)
	}
	srv2 := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: loaded1.RequireAuth,
		Token:       loaded1.Token,
		ConfigPath:  cfgPath,
		Client:      client.New(client.Config{HTTPURL: coreMock.URL}),
	})
	u2, err := srv2.Start()
	if err != nil {
		t.Fatalf("Start with ephemeral token failed: %v", err)
	}
	parts2 := strings.Split(u2, "#token=")
	if len(parts2) != 2 || parts2[1] == "" {
		t.Fatalf("expected ephemeral #token= in phase 2 launch URL, got %q", u2)
	}
	baseURL2, ephTok := strings.TrimRight(parts2[0], "/"), parts2[1]

	req2, _ := http.NewRequest(http.MethodPatch, baseURL2+"/webui/config", bytes.NewBufferString(`{"listen":"0.0.0.0:35599","allowLan":true,"requireAuth":true,"token":"`+staticTok+`"}`))
	req2.Header.Set("Authorization", "Bearer "+ephTok)
	req2.Header.Set("X-NH-Control", "1")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil || resp2.StatusCode != http.StatusOK {
		t.Fatalf("authenticated LAN+token PATCH failed: resp=%v err=%v", resp2, err)
	}
	rawResp2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if strings.Contains(string(rawResp2), staticTok) {
		t.Fatalf("raw token must never be echoed in PublicConfig response: %s", string(rawResp2))
	}
	var pub2 PublicConfig
	_ = json.Unmarshal(rawResp2, &pub2)
	if !pub2.AllowLAN || !pub2.RequireAuth || !pub2.TokenConfigured || !pub2.RestartRequired {
		t.Fatalf("unexpected updated PublicConfig: %+v", pub2)
	}
	_ = srv2.Stop()

	// Phase 3: Restart with saved static token -> static token must never be printed in launch URL.
	loaded2, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig phase 2 failed: %v", err)
	}
	if loaded2.Listen != "0.0.0.0:35599" || !loaded2.AllowLAN || !loaded2.RequireAuth || loaded2.Token != staticTok {
		t.Fatalf("unexpected persisted config: %+v", loaded2)
	}
	srv3 := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: loaded2.RequireAuth,
		Token:       loaded2.Token,
		ConfigPath:  cfgPath,
		Client:      client.New(client.Config{HTTPURL: coreMock.URL}),
	})
	u3, err := srv3.Start()
	if err != nil {
		t.Fatalf("Start with static token failed: %v", err)
	}
	_ = srv3.Stop()
	if strings.Contains(u3, staticTok) {
		t.Fatalf("static token must not be printed in launch URL: %s", u3)
	}
}

func TestWebUIDynamicClientProviderPicksUpCoreRestart(t *testing.T) {
	var activeSecret atomic.Value
	activeSecret.Store("secret-v1-0123456789abcdef")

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
	currentCli.Store(client.New(client.Config{HTTPURL: coreMock.URL, Secret: "secret-v1-0123456789abcdef"}))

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

	r1, err := http.Get(baseURL + "/api/v1/info")
	if err != nil || r1.StatusCode != http.StatusOK {
		t.Fatalf("v1 request failed: %v err=%v", r1, err)
	}
	_ = r1.Body.Close()

	activeSecret.Store("secret-v2-0123456789abcdef")
	currentCli.Store(client.New(client.Config{HTTPURL: coreMock.URL, Secret: "secret-v2-0123456789abcdef"}))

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

func TestWebUIV12HardeningGuards(t *testing.T) {
	dir := t.TempDir()

	// 1. LoadConfig rejects unknown JSON fields and trailing garbage.
	unknownCfg := filepath.Join(dir, "unknown.json")
	if err := os.WriteFile(unknownCfg, []byte(`{"require_auth":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	setTestFilePrivate(t, unknownCfg)
	if _, err := LoadConfig(unknownCfg); err == nil {
		t.Fatalf("expected LoadConfig to reject unknown field 'require_auth'")
	}
	trailingCfg := filepath.Join(dir, "trailing.json")
	if err := os.WriteFile(trailingCfg, []byte(`{"listen":"127.0.0.1:35567"}{"extra":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	setTestFilePrivate(t, trailingCfg)
	if _, err := LoadConfig(trailingCfg); err == nil {
		t.Fatalf("expected LoadConfig to reject trailing JSON data")
	}

	// 2. Non-ASCII / whitespace static token rejected.
	if err := ValidateConfig(Config{Listen: DefaultListen, RequireAuth: true, Token: "token with spaces 12345"}); err == nil {
		t.Fatalf("expected whitespace token to be rejected")
	}
	if err := ValidateConfig(Config{Listen: DefaultListen, RequireAuth: true, Token: "中文令牌测试值超过十六字节啦啦"}); err == nil {
		t.Fatalf("expected non-ASCII token to be rejected")
	}

	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer coreMock.Close()

	// 3. Server started with saved token but RequireAuth=false (simulating CLI temporary no-auth override).
	srv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: false,
		Token:       "pre-saved-static-token-2026",
		Client:      client.New(client.Config{HTTPURL: coreMock.URL}),
	})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	baseURL := strings.TrimRight(launchURL, "/")
	doneCh := srv.Done()

	// GET with Sec-Fetch-Site: cross-site must be rejected (403).
	reqCrossGet, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/info", nil)
	reqCrossGet.Header.Set("Sec-Fetch-Site", "cross-site")
	rCrossGet, err := http.DefaultClient.Do(reqCrossGet)
	if err != nil {
		t.Fatal(err)
	}
	_ = rCrossGet.Body.Close()
	if rCrossGet.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site GET, got %d", rCrossGet.StatusCode)
	}

	// Scheme mismatch (https Origin against plain http server) and Origin with path/userinfo rejected (403).
	hostOnly := strings.TrimPrefix(baseURL, "http://")
	for _, badOrigin := range []string{
		"https://" + hostOnly,
		"http://user@" + hostOnly,
		"http://" + hostOnly + "/subpath",
	} {
		req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/info", nil)
		req.Header.Set("Origin", badOrigin)
		resp, rerr := http.DefaultClient.Do(req)
		if rerr != nil {
			t.Fatal(rerr)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for malformed/scheme-mismatch Origin %q, got %d", badOrigin, resp.StatusCode)
		}
	}

	// Encoded dot-segment traversal under /api/v1/ rejected (400).
	travReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/rules/%2e%2e", nil)
	rTrav, err := http.DefaultClient.Do(travReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = rTrav.Body.Close()
	if rTrav.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for encoded traversal path, got %d", rTrav.StatusCode)
	}

	// POST /webui/sse-ticket when auth is disabled rejected (400).
	tReq, _ := http.NewRequest(http.MethodPost, baseURL+"/webui/sse-ticket", strings.NewReader(`{}`))
	tReq.Header.Set("X-NH-Control", "1")
	tResp, err := http.DefaultClient.Do(tReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = tResp.Body.Close()
	if tResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for /webui/sse-ticket when auth disabled, got %d", tResp.StatusCode)
	}

	// Unauthenticated PATCH attempting to clear pre-saved static token rejected (403).
	clrReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", strings.NewReader(`{"clearToken":true}`))
	clrReq.Header.Set("X-NH-Control", "1")
	clrResp, err := http.DefaultClient.Do(clrReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = clrResp.Body.Close()
	if clrResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when unauth PATCH tries to clear pre-saved token, got %d", clrResp.StatusCode)
	}

	// Trailing JSON tokens in PATCH rejected (400).
	trReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", strings.NewReader(`{"requireAuth":true}{"extra":1}`))
	trReq.Header.Set("X-NH-Control", "1")
	trResp, err := http.DefaultClient.Do(trReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = trResp.Body.Close()
	if trResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for trailing JSON data in PATCH, got %d", trResp.StatusCode)
	}

	if err := srv.Stop(); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	select {
	case <-doneCh:
	default:
		t.Fatalf("expected Done() channel to be closed after Stop()")
	}
}

func TestWebUIAuth401VsCore502AndReadDeadlineClear(t *testing.T) {
	// 1. Slow upstream POST exceeding proxyBodyReadTimeout must succeed (proving deadline cleared at body EOF).
	var refreshCount atomic.Int32
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/subscriptions/sync-all":
			_, _ = io.ReadAll(r.Body)
			time.Sleep(240 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `[]`)
		case "/api/v1/snapshot":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"UNAUTHORIZED","message":"stale core secret"}}`)
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	defer coreMock.Close()

	srv := NewServer(Options{
		Listen: "127.0.0.1:0",
		Client: client.New(client.Config{HTTPURL: coreMock.URL, Secret: "old-secret-0123456789abcdef"}),
		OnCoreUnauthorized: func() {
			refreshCount.Add(1)
		},
	})
	srv.proxyBodyReadTimeout = 80 * time.Millisecond

	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer srv.Stop()
	baseURL := strings.TrimRight(launchURL, "/")

	// Verify all modular JS assets serve 200 OK.
	for _, asset := range []string{"/i18n.js", "/api.js", "/backup.js", "/modals.js", "/views_core.js", "/views_ops.js", "/app.js"} {
		r, err := http.Get(baseURL + asset)
		if err != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("expected static asset %s to serve 200, got resp=%v err=%v", asset, r, err)
		}
		_ = r.Body.Close()
	}

	// Slow POST with request body must NOT be aborted by lingering 80ms read deadline.
	slowReq, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/subscriptions/sync-all", strings.NewReader(`{"force":true}`))
	slowReq.Header.Set("X-NH-Control", "1")
	slowResp, err := http.DefaultClient.Do(slowReq)
	if err != nil {
		t.Fatalf("slow upstream POST failed: %v", err)
	}
	_ = slowResp.Body.Close()
	if slowResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for slow upstream POST after body EOF, got %d", slowResp.StatusCode)
	}

	// Upstream Core 401 must map to 502 CORE_UNAUTHORIZED and trigger OnCoreUnauthorized refresh.
	snapResp, err := http.Get(baseURL + "/api/v1/snapshot")
	if err != nil {
		t.Fatalf("snapshot request failed: %v", err)
	}
	snapBody, _ := io.ReadAll(snapResp.Body)
	_ = snapResp.Body.Close()
	if snapResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected upstream Core 401 to map to 502 Bad Gateway, got %d (%s)", snapResp.StatusCode, string(snapBody))
	}
	if !strings.Contains(string(snapBody), `"CORE_UNAUTHORIZED"`) {
		t.Fatalf("expected CORE_UNAUTHORIZED error code, got %s", string(snapBody))
	}
	if refreshCount.Load() != 1 {
		t.Fatalf("expected OnCoreUnauthorized refresh callback to fire once, got %d", refreshCount.Load())
	}

	// 2. WebUI-originated 401 MUST be tagged WEBUI_UNAUTHORIZED.
	srvAuth := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: true,
		Client:      client.New(client.Config{HTTPURL: coreMock.URL}),
	})
	authURL, err := srvAuth.Start()
	if err != nil {
		t.Fatalf("Start auth server failed: %v", err)
	}
	defer srvAuth.Stop()
	authBase := strings.TrimRight(strings.Split(authURL, "#")[0], "/")
	unauthResp, err := http.Get(authBase + "/api/v1/snapshot")
	if err != nil {
		t.Fatal(err)
	}
	unauthBody, _ := io.ReadAll(unauthResp.Body)
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(unauthBody), `"WEBUI_UNAUTHORIZED"`) {
		t.Fatalf("expected 401 WEBUI_UNAUTHORIZED, got %d (%s)", unauthResp.StatusCode, string(unauthBody))
	}
}

func TestWebUICLIOverridePreservesPersistedConfigAndBlocksTokenOracle(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "webui.json")
	persisted := Config{
		Listen:      "127.0.0.1:35567",
		AllowLAN:    false,
		RequireAuth: true,
		Token:       "persisted-secret-token-2026",
	}
	if err := SaveConfig(cfgPath, persisted); err != nil {
		t.Fatal(err)
	}

	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}))
	defer coreMock.Close()

	// Simulate `nhctl webui --webui-auth=false`: temporary runtime override with PersistedConfig preserved.
	srv := NewServer(Options{
		Listen:          "127.0.0.1:0",
		RequireAuth:     false,
		Token:           persisted.Token,
		ConfigPath:      cfgPath,
		PersistedConfig: &persisted,
		Client:          client.New(client.Config{HTTPURL: coreMock.URL}),
	})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer srv.Stop()
	baseURL := strings.TrimRight(launchURL, "/")

	// Unauthenticated PATCH submitting even the EXACT matching static token must return 403 (no 403-vs-200 oracle).
	probeReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", strings.NewReader(`{"token":"persisted-secret-token-2026"}`))
	probeReq.Header.Set("X-NH-Control", "1")
	probeResp, err := http.DefaultClient.Do(probeReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = probeResp.Body.Close()
	if probeResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unauth PATCH submitting existing static token (anti-oracle), got %d", probeResp.StatusCode)
	}

	// Updating only listen address via PATCH must NOT clobber persisted requireAuth=true or token in webui.json.
	patchReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", strings.NewReader(`{"listen":"127.0.0.1:35588"}`))
	patchReq.Header.Set("X-NH-Control", "1")
	patchResp, err := http.DefaultClient.Do(patchReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = patchResp.Body.Close()
	if patchResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 updating listen address, got %d", patchResp.StatusCode)
	}

	reloaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig after PATCH failed: %v", err)
	}
	if reloaded.Listen != "127.0.0.1:35588" || !reloaded.RequireAuth || reloaded.Token != persisted.Token {
		t.Fatalf("CLI temporary override clobbered persisted webui.json: %+v", reloaded)
	}
}

func TestWebUIAuthDowngradeOverrideClearRateLimitAndBadCoreClient(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "webui.json")
	persisted := Config{
		Listen:      "127.0.0.1:0",
		AllowLAN:    false,
		RequireAuth: true,
		Token:       "persisted-secret-token-2026",
	}
	if err := SaveConfig(cfgPath, persisted); err != nil {
		t.Fatal(err)
	}

	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer coreMock.Close()

	// 1. Temporary --webui-auth=false run while persisted webui.json has requireAuth=true:
	//    PATCH attempting requireAuth=false MUST fail with 403 FORBIDDEN_UNAUTH_CHANGE.
	srv := NewServer(Options{
		Listen:          "127.0.0.1:0",
		RequireAuth:     false,
		Token:           persisted.Token,
		ConfigPath:      cfgPath,
		PersistedConfig: &persisted,
		Client:          client.New(client.Config{HTTPURL: coreMock.URL}),
	})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	baseURL := strings.TrimRight(launchURL, "/")

	downgradeReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", strings.NewReader(`{"requireAuth":false}`))
	downgradeReq.Header.Set("X-NH-Control", "1")
	downgradeResp, err := http.DefaultClient.Do(downgradeReq)
	if err != nil {
		_ = srv.Stop()
		t.Fatal(err)
	}
	downgradeBody, _ := io.ReadAll(downgradeResp.Body)
	_ = downgradeResp.Body.Close()
	if downgradeResp.StatusCode != http.StatusForbidden || !strings.Contains(string(downgradeBody), `"FORBIDDEN_UNAUTH_CHANGE"`) {
		_ = srv.Stop()
		t.Fatalf("expected 403 FORBIDDEN_UNAUTH_CHANGE downgrading persisted requireAuth, got %d (%s)", downgradeResp.StatusCode, string(downgradeBody))
	}

	// 2. Valid PATCH (updating listen address) MUST clear s.overrideCfg so Stop+Start activates persisted requireAuth=true.
	okPatchReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", strings.NewReader(`{"listen":"127.0.0.1:0"}`))
	okPatchReq.Header.Set("X-NH-Control", "1")
	okPatchResp, err := http.DefaultClient.Do(okPatchReq)
	if err != nil {
		_ = srv.Stop()
		t.Fatal(err)
	}
	_ = okPatchResp.Body.Close()
	if okPatchResp.StatusCode != http.StatusOK {
		_ = srv.Stop()
		t.Fatalf("expected 200 updating listen, got %d", okPatchResp.StatusCode)
	}
	if err := srv.Stop(); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	restartedURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Restart after PATCH failed: %v", err)
	}
	defer srv.Stop()
	restartedBase := strings.TrimRight(strings.Split(restartedURL, "#")[0], "/")
	unauthAfterRestart, err := http.Get(restartedBase + "/api/v1/info")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthAfterRestart.Body.Close()
	if unauthAfterRestart.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected restarted WebUI to enforce persisted requireAuth=true after overrideCfg cleared, got %d", unauthAfterRestart.StatusCode)
	}

	// 3. Per-IP auth-failure rate limiter:
	//    - Repeated LAN failures return 429 RATE_LIMITED + Retry-After and block subsequent LAN requests.
	//    - IPv6 clients in the same /64 share a bucket.
	//    - Valid token on loopback is NEVER locked out even after exceeding failure threshold on loopback.
	const tok = "strong-lan-token-1234567890"
	lanSrv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		AllowLAN:    true,
		RequireAuth: true,
		Token:       tok,
		Client:      client.New(client.Config{HTTPURL: coreMock.URL}),
	})
	lanHandler, err := lanSrv.buildHandler(NormalizeConfig(Config{
		Listen:      "0.0.0.0:35567",
		AllowLAN:    true,
		RequireAuth: true,
		Token:       tok,
	}), tok)
	if err != nil {
		t.Fatalf("buildHandler failed: %v", err)
	}

	// Drive LAN IP 192.0.2.55 to lockout.
	for i := 0; i < defaultAuthFailureLimit-1; i++ {
		req := httptest.NewRequest(http.MethodGet, "http://192.0.2.1:35567/api/v1/info", nil)
		req.RemoteAddr = "192.0.2.55:44321"
		req.Header.Set("Authorization", "Bearer wrong-token")
		rec := httptest.NewRecorder()
		lanHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("LAN attempt %d: expected 401, got %d", i+1, rec.Code)
		}
	}
	// Limit-th failure triggers 429 RATE_LIMITED + Retry-After.
	{
		req := httptest.NewRequest(http.MethodGet, "http://192.0.2.1:35567/api/v1/info", nil)
		req.RemoteAddr = "192.0.2.55:44322"
		req.Header.Set("Authorization", "Bearer wrong-token")
		rec := httptest.NewRecorder()
		lanHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), `"RATE_LIMITED"`) || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("expected 429 RATE_LIMITED with Retry-After on threshold hit, got %d hdr=%q body=%s", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
		}
	}
	// While blocked, even a valid token from the same blocked LAN IP is rejected with 429.
	{
		req := httptest.NewRequest(http.MethodGet, "http://192.0.2.1:35567/api/v1/info", nil)
		req.RemoteAddr = "192.0.2.55:44323"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		lanHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("expected blocked LAN IP to remain 429 during cooldown, got %d", rec.Code)
		}
	}
	// Different LAN IP (192.0.2.99) is unaffected and succeeds with valid token.
	{
		req := httptest.NewRequest(http.MethodGet, "http://192.0.2.1:35567/api/v1/info", nil)
		req.RemoteAddr = "192.0.2.99:55000"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		lanHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected separate LAN IP with valid token to return 200, got %d", rec.Code)
		}
	}
	// IPv6 /64 normalization: rotating host suffix within same /64 hits the same rate-limit bucket.
	k1, lb1 := authRateLimitKey("[2001:db8:abcd:1::1]:5000")
	k2, lb2 := authRateLimitKey("[2001:db8:abcd:1::dead:beef]:5001")
	if lb1 || lb2 || k1 != k2 {
		t.Fatalf("expected same /64 IPv6 bucket, got (%q,%v) vs (%q,%v)", k1, lb1, k2, lb2)
	}
	// Loopback valid token is NEVER locked out even after exceeding bad-token failures on loopback.
	for i := 0; i < defaultAuthFailureLimit+2; i++ {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/api/v1/info", nil)
		req.RemoteAddr = "127.0.0.1:50000"
		req.Header.Set("Authorization", "Bearer wrong-loopback")
		rec := httptest.NewRecorder()
		lanHandler.ServeHTTP(rec, req)
		if i == defaultAuthFailureLimit-1 && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("expected bad loopback request #%d to be throttled (429), got %d", i+1, rec.Code)
		}
	}
	{
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/api/v1/info", nil)
		req.RemoteAddr = "127.0.0.1:50001"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		lanHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected valid token on loopback to NEVER be locked out, got %d (%s)", rec.Code, rec.Body.String())
		}
	}

	// 4. proxyToCore MUST fail closed when Client.Err() != nil (cleartext non-loopback Core URL).
	badCli := client.New(client.Config{HTTPURL: "http://192.0.2.10:35566", Secret: "top-secret-0123456789abcdef"})
	defer badCli.Close()
	badCoreSrv := NewServer(Options{
		Listen: "127.0.0.1:0",
		Client: badCli,
	})
	badCoreURL, err := badCoreSrv.Start()
	if err != nil {
		t.Fatalf("Start badCoreSrv failed: %v", err)
	}
	defer badCoreSrv.Stop()
	badResp, err := http.Get(strings.TrimRight(badCoreURL, "/") + "/api/v1/info")
	if err != nil {
		t.Fatal(err)
	}
	badBody, _ := io.ReadAll(badResp.Body)
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadGateway || !strings.Contains(string(badBody), `"BAD_CORE_URL"`) {
		t.Fatalf("expected 502 BAD_CORE_URL for invalid Core client URL, got %d (%s)", badResp.StatusCode, string(badBody))
	}
}

func TestWebUIBodyCapNonGETEventsDeadlineAndCSP(t *testing.T) {
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer coreMock.Close()

	srv := NewServer(Options{
		Listen: "127.0.0.1:0",
		Client: client.New(client.Config{HTTPURL: coreMock.URL}),
	})
	if srv.maxProxyBody() != 8<<20 {
		t.Fatalf("expected default maxProxyBody() = 8 MiB, got %d", srv.maxProxyBody())
	}
	srv.proxyMaxBodyBytes = 1024
	srv.proxyBodyReadTimeout = 100 * time.Millisecond

	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer srv.Stop()
	baseURL := strings.TrimRight(launchURL, "/")

	// 1. CSP includes form-action 'self'.
	idxResp, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatal(err)
	}
	csp := idxResp.Header.Get("Content-Security-Policy")
	_ = idxResp.Body.Close()
	if !strings.Contains(csp, "form-action 'self'") {
		t.Fatalf("expected CSP to include form-action 'self', got %q", csp)
	}

	// 2. Known Content-Length > limit returns 413 BODY_TOO_LARGE.
	oversized := strings.Repeat("a", 2048)
	req1, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/rules", strings.NewReader(oversized))
	req1.Header.Set("X-NH-Control", "1")
	resp1, err := http.DefaultClient.Do(req1)
	if err != nil {
		t.Fatal(err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if resp1.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(string(body1), `"BODY_TOO_LARGE"`) {
		t.Fatalf("expected 413 BODY_TOO_LARGE for oversized known-length POST, got %d (%s)", resp1.StatusCode, string(body1))
	}

	// 3. Chunked (unknown Content-Length) > limit also returns 413 BODY_TOO_LARGE via MaxBytesReader.
	prChunk, pwChunk := io.Pipe()
	go func() {
		_, _ = pwChunk.Write([]byte(oversized))
		_ = pwChunk.Close()
	}()
	reqChunk, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/rules", prChunk)
	reqChunk.ContentLength = -1
	reqChunk.Header.Set("X-NH-Control", "1")
	respChunk, err := http.DefaultClient.Do(reqChunk)
	if err != nil {
		t.Fatal(err)
	}
	bodyChunk, _ := io.ReadAll(respChunk.Body)
	_ = respChunk.Body.Close()
	if respChunk.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(string(bodyChunk), `"BODY_TOO_LARGE"`) {
		t.Fatalf("expected 413 BODY_TOO_LARGE for oversized chunked POST, got %d (%s)", respChunk.StatusCode, string(bodyChunk))
	}

	// 4. POST /api/v1/events MUST enforce body read deadline (only GET /api/v1/events is exempt).
	prSlow, pwSlow := io.Pipe()
	defer pwSlow.Close()
	reqSlow, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/events", prSlow)
	reqSlow.ContentLength = -1
	reqSlow.Header.Set("X-NH-Control", "1")

	start := time.Now()
	respSlow, err := http.DefaultClient.Do(reqSlow)
	elapsed := time.Since(start)
	if respSlow != nil {
		_ = respSlow.Body.Close()
	}
	if err == nil && respSlow.StatusCode == http.StatusOK {
		t.Fatalf("expected stalled POST /api/v1/events to fail via body read deadline, got 200 OK")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected stalled POST /api/v1/events to abort quickly via 100ms read deadline, took %v", elapsed)
	}
}

func TestWebUISSEStreamCapsAndTicketLimit(t *testing.T) {
	releaseStreams := make(chan struct{})
	sseEntered := make(chan struct{}, 32)
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/events" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			select {
			case sseEntered <- struct{}{}:
			default:
			}
			select {
			case <-releaseStreams:
			case <-r.Context().Done():
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer coreMock.Close()

	const tok = "strong-test-token-for-sse-cap"
	srv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		AllowLAN:    true,
		RequireAuth: true,
		Token:       tok,
		Client:      client.New(client.Config{HTTPURL: coreMock.URL}),
	})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() {
		close(releaseStreams)
		_ = srv.Stop()
	}()
	baseURL := strings.TrimRight(launchURL, "/")

	// 1. SSE ticket limit: mint maxSSETickets valid tickets; next mint MUST return 429 RATE_LIMITED
	//    without evicting ticket #1!
	var firstTicket string
	for i := 0; i < maxSSETickets; i++ {
		req, _ := http.NewRequest(http.MethodPost, baseURL+"/webui/sse-ticket", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-NH-Control", "1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("ticket #%d failed: resp=%v err=%v", i+1, resp, err)
		}
		var payload struct {
			Ticket string `json:"ticket"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&payload)
		_ = resp.Body.Close()
		if i == 0 {
			firstTicket = payload.Ticket
		}
	}
	overReq, _ := http.NewRequest(http.MethodPost, baseURL+"/webui/sse-ticket", strings.NewReader(`{}`))
	overReq.Header.Set("Authorization", "Bearer "+tok)
	overReq.Header.Set("X-NH-Control", "1")
	overResp, err := http.DefaultClient.Do(overReq)
	if err != nil {
		t.Fatal(err)
	}
	overBody, _ := io.ReadAll(overResp.Body)
	_ = overResp.Body.Close()
	if overResp.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(overBody), `"RATE_LIMITED"`) {
		t.Fatalf("expected 429 RATE_LIMITED on ticket overflow, got %d (%s)", overResp.StatusCode, string(overBody))
	}
	if !srv.redeemSSETicket(firstTicket) {
		t.Fatalf("expected first active SSE ticket to remain valid (not evicted on overflow)")
	}

	// 2. Concurrent SSE per-IP cap (maxPerIPSSEStreams = 4): 5th stream returns 429 RATE_LIMITED.
	httpCli := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 10}}
	defer httpCli.CloseIdleConnections()

	var openResps []*http.Response
	for i := 0; i < maxPerIPSSEStreams; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/v1/events", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := httpCli.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("SSE stream #%d failed: resp=%v err=%v", i+1, resp, err)
		}
		openResps = append(openResps, resp)
	}

	req5, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/events", nil)
	req5.Header.Set("Authorization", "Bearer "+tok)
	resp5, err := httpCli.Do(req5)
	if err != nil {
		t.Fatal(err)
	}
	body5, _ := io.ReadAll(resp5.Body)
	_ = resp5.Body.Close()
	if resp5.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body5), `"RATE_LIMITED"`) {
		t.Fatalf("expected 5th concurrent SSE stream from same IP to return 429 RATE_LIMITED, got %d (%s)", resp5.StatusCode, string(body5))
	}

	for _, r := range openResps {
		_ = r.Body.Close()
	}

	// 3. Total SSE cap (maxTotalSSEStreams = 16 across distinct client IPs).
	srvCap := NewServer(Options{Listen: "127.0.0.1:0", Client: client.New(client.Config{HTTPURL: coreMock.URL})})
	var releases []func()
	for i := 0; i < maxTotalSSEStreams; i++ {
		ip := "192.0.2." + strconv.Itoa(1+i/maxPerIPSSEStreams) + ":40000"
		rel, ok := srvCap.acquireSSESlot(ip)
		if !ok {
			t.Fatalf("expected slot #%d (%s) to succeed", i+1, ip)
		}
		releases = append(releases, rel)
	}
	if _, ok := srvCap.acquireSSESlot("192.0.2.99:40000"); ok {
		t.Fatalf("expected 17th total SSE stream to be rejected")
	}
	releases[0]()
	relAfter, ok := srvCap.acquireSSESlot("192.0.2.99:40000")
	if !ok {
		t.Fatalf("expected slot acquisition to succeed after releasing a stream")
	}
	relAfter()
	for _, rel := range releases[1:] {
		rel()
	}
}

func TestWebUIPanicRecoveryAndQuietErrorLogs(t *testing.T) {
	// 1. Panic recovery returns sanitized 500 INTERNAL_ERROR JSON without leaking panic text.
	h := withPanicRecovery(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("sensitive-internal-secret-boom")
	}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/api/v1/info", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on panic, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "sensitive-internal-secret-boom") {
		t.Fatalf("panic detail leaked into HTTP response: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"INTERNAL_ERROR"`) {
		t.Fatalf("expected INTERNAL_ERROR JSON body, got %s", rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on panic 500")
	}

	// 2. http.ErrAbortHandler MUST be re-panicked so net/http can abort cleanly.
	abortHandler := withPanicRecovery(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	var gotPanic any
	func() {
		defer func() { gotPanic = recover() }()
		abortHandler.ServeHTTP(httptest.NewRecorder(), req)
	}()
	if gotPanic != http.ErrAbortHandler {
		t.Fatalf("expected http.ErrAbortHandler to be re-panicked, got %v", gotPanic)
	}

	// 3. ReverseProxy and http.Server both configure non-nil quiet ErrorLog.
	rp := newCoreReverseProxy(nil)
	if rp.ErrorLog == nil {
		t.Fatalf("expected ReverseProxy.ErrorLog to be configured (quiet)")
	}
	srv := NewServer(Options{Listen: "127.0.0.1:0"})
	if _, err := srv.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	srv.mu.Lock()
	hasErrLog := srv.httpSrv != nil && srv.httpSrv.ErrorLog != nil
	srv.mu.Unlock()
	_ = srv.Stop()
	if !hasErrLog {
		t.Fatalf("expected http.Server.ErrorLog to be configured (quiet)")
	}

	// 4. writeDeadlineResponseWriter sets a write deadline before Write/Flush and clears it after success.
	dlRW := &deadlineRecorderRW{ResponseRecorder: httptest.NewRecorder()}
	rc := http.NewResponseController(dlRW)
	wdw := &writeDeadlineResponseWriter{ResponseWriter: dlRW, rc: rc, timeout: 2 * time.Second}
	if _, err := wdw.Write([]byte("data: ping\n\n")); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	wdw.Flush()
	if len(dlRW.deadlines) < 4 || dlRW.deadlines[0].IsZero() || !dlRW.deadlines[1].IsZero() || dlRW.deadlines[2].IsZero() || !dlRW.deadlines[3].IsZero() {
		t.Fatalf("expected non-zero then cleared write deadlines on Write and Flush, got %v", dlRW.deadlines)
	}
}

type deadlineRecorderRW struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (d *deadlineRecorderRW) SetWriteDeadline(t time.Time) error {
	d.deadlines = append(d.deadlines, t)
	return nil
}

func TestWebUIProxyHostsRawCDNProviderQueryAndSpeedTestRoutes(t *testing.T) {
	const coreSecret = "core-secret-new-features"
	var gotPutHostsRawBody string
	var gotPutCtrlHdr string
	var gotRefreshProvider string
	var gotRefreshHasTicket bool

	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+coreSecret {
			http.Error(w, "unauthorized core", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/hosts/raw":
			_, _ = io.WriteString(w, `{"path":"/etc/hosts","writable":true,"digest":"d1","sizeBytes":10,"content":"127.0.0.1 localhost\n"}`)
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/hosts/raw":
			gotPutCtrlHdr = r.Header.Get("X-NH-Control")
			raw, _ := io.ReadAll(r.Body)
			gotPutHostsRawBody = string(raw)
			_, _ = io.WriteString(w, `{"action":"manual","success":true,"hostsCommitted":true,"entryCount":1,"flush":{"status":"ok"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cloudflare/refresh":
			gotRefreshProvider = r.URL.Query().Get("provider")
			gotRefreshHasTicket = r.URL.Query().Has("ticket") || r.URL.Query().Has("token")
			_, _ = io.WriteString(w, `{"enabled":true,"poolSize":64,"providers":[{"id":"bunny","name":"Bunny CDN","origin":"remote","poolSize":64}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/speed-test/status":
			_, _ = io.WriteString(w, `{"running":false,"enabled":false,"intervalSec":3600,"applyOnSuccess":false}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/speed-test/start":
			_, _ = io.WriteString(w, `{"running":true,"enabled":true,"intervalSec":3600}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/speed-test/stop":
			_, _ = io.WriteString(w, `{"running":false,"enabled":true,"intervalSec":3600}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/speed-test/run":
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"jobId":"st-job-1","kind":"probe","status":"running"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer coreMock.Close()

	// Default loopback WebUI (NO token authentication required by default).
	cli := client.New(client.Config{HTTPURL: coreMock.URL, Secret: coreSecret})
	defer cli.Close()
	srv := NewServer(Options{Listen: "127.0.0.1:0", Client: cli})
	srv.proxyMaxBodyBytes = 1024 // Bounded test cap to verify MaxBytesReader on PUT /api/v1/hosts/raw
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start WebUI failed: %v", err)
	}
	defer srv.Stop()
	baseURL := strings.TrimRight(launchURL, "/")

	// 1. PUT /api/v1/hosts/raw security checks: missing X-NH-Control, bad Origin, bad Sec-Fetch-Site, oversized body.
	reqNoCtrl, _ := http.NewRequest(http.MethodPut, baseURL+"/api/v1/hosts/raw", strings.NewReader(`{"content":"x"}`))
	respNoCtrl, err := http.DefaultClient.Do(reqNoCtrl)
	if err != nil {
		t.Fatal(err)
	}
	_ = respNoCtrl.Body.Close()
	if respNoCtrl.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for PUT /api/v1/hosts/raw without X-NH-Control, got %d", respNoCtrl.StatusCode)
	}

	reqBadOrigin, _ := http.NewRequest(http.MethodPut, baseURL+"/api/v1/hosts/raw", strings.NewReader(`{"content":"x"}`))
	reqBadOrigin.Header.Set("X-NH-Control", "1")
	reqBadOrigin.Header.Set("Origin", "http://evil.example")
	respBadOrigin, _ := http.DefaultClient.Do(reqBadOrigin)
	_ = respBadOrigin.Body.Close()
	if respBadOrigin.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin PUT /api/v1/hosts/raw, got %d", respBadOrigin.StatusCode)
	}

	reqCrossSite, _ := http.NewRequest(http.MethodPut, baseURL+"/api/v1/hosts/raw", strings.NewReader(`{"content":"x"}`))
	reqCrossSite.Header.Set("X-NH-Control", "1")
	reqCrossSite.Header.Set("Sec-Fetch-Site", "cross-site")
	respCrossSite, _ := http.DefaultClient.Do(reqCrossSite)
	_ = respCrossSite.Body.Close()
	if respCrossSite.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site PUT /api/v1/hosts/raw, got %d", respCrossSite.StatusCode)
	}

	reqTooBig, _ := http.NewRequest(http.MethodPut, baseURL+"/api/v1/hosts/raw", strings.NewReader(`{"content":"`+strings.Repeat("a", 2048)+`"}`))
	reqTooBig.Header.Set("X-NH-Control", "1")
	respTooBig, _ := http.DefaultClient.Do(reqTooBig)
	_ = respTooBig.Body.Close()
	if respTooBig.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized PUT /api/v1/hosts/raw, got %d", respTooBig.StatusCode)
	}

	// Valid PUT /api/v1/hosts/raw succeeds cleanly on default no-auth loopback!
	putPayload := `{"content":"127.0.0.1 localhost\n","expectedDigest":"d1","createBackup":true,"flushDns":true}`
	reqOk, _ := http.NewRequest(http.MethodPut, baseURL+"/api/v1/hosts/raw", strings.NewReader(putPayload))
	reqOk.Header.Set("X-NH-Control", "1")
	reqOk.Header.Set("Origin", baseURL)
	reqOk.Header.Set("Sec-Fetch-Site", "same-origin")
	respOk, err := http.DefaultClient.Do(reqOk)
	if err != nil {
		t.Fatal(err)
	}
	_ = respOk.Body.Close()
	if respOk.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for valid PUT /api/v1/hosts/raw, got %d", respOk.StatusCode)
	}
	if gotPutCtrlHdr != "1" || gotPutHostsRawBody != putPayload {
		t.Fatalf("unexpected proxied PUT /api/v1/hosts/raw: ctrl=%q body=%q", gotPutCtrlHdr, gotPutHostsRawBody)
	}

	// 2. POST /api/v1/cloudflare/refresh?provider=bunny preserves ?provider= while stripping ?token= and ?ticket=!
	reqRef, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/cloudflare/refresh?provider=bunny&ticket=stripme&token=stripme2", strings.NewReader(`{}`))
	reqRef.Header.Set("X-NH-Control", "1")
	respRef, err := http.DefaultClient.Do(reqRef)
	if err != nil {
		t.Fatal(err)
	}
	_ = respRef.Body.Close()
	if respRef.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for POST /api/v1/cloudflare/refresh?provider=bunny, got %d", respRef.StatusCode)
	}
	if gotRefreshProvider != "bunny" {
		t.Fatalf("expected provider=bunny to be preserved by ReverseProxy, got %q", gotRefreshProvider)
	}
	if gotRefreshHasTicket {
		t.Fatalf("expected token/ticket query params to be stripped before forwarding to Core")
	}

	// 3. /api/v1/speed-test/* routes (status, start, stop, run -> 202)
	rSt, err := http.Get(baseURL + "/api/v1/speed-test/status")
	if err != nil || rSt.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/speed-test/status failed: resp=%v err=%v", rSt, err)
	}
	_ = rSt.Body.Close()

	for _, tc := range []struct {
		path string
		want int
	}{
		{"/api/v1/speed-test/start", http.StatusOK},
		{"/api/v1/speed-test/stop", http.StatusOK},
		{"/api/v1/speed-test/run", http.StatusAccepted},
	} {
		req, _ := http.NewRequest(http.MethodPost, baseURL+tc.path, strings.NewReader(`{}`))
		req.Header.Set("X-NH-Control", "1")
		resp, rerr := http.DefaultClient.Do(req)
		if rerr != nil {
			t.Fatalf("POST %s failed: %v", tc.path, rerr)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("POST %s got %d, want %d (body=%s)", tc.path, resp.StatusCode, tc.want, string(body))
		}
	}
}

func TestWebUIProxyDetailedLogsRoutesAndGuards(t *testing.T) {
	const coreSecret = "core-secret-logging-v14"
	var gotLogsQuery string
	var gotLogsHasToken bool
	var gotDeleteCalled atomic.Bool
	var gotDeleteCtrlHdr string
	var gotPatchBody string

	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+coreSecret {
			http.Error(w, "unauthorized core", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/logs":
			gotLogsQuery = r.URL.RawQuery
			gotLogsHasToken = r.URL.Query().Has("token") || r.URL.Query().Has("ticket")
			_, _ = io.WriteString(w, `[{"seq":1,"level":"warn","component":"proxy","message":"sni retry","fields":{"port":443}}]`)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/logs":
			gotDeleteCalled.Store(true)
			gotDeleteCtrlHdr = r.Header.Get("X-NH-Control")
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			raw, _ := io.ReadAll(r.Body)
			gotPatchBody = string(raw)
			_, _ = io.WriteString(w, `{"version":2}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer coreMock.Close()

	cli := client.New(client.Config{HTTPURL: coreMock.URL, Secret: coreSecret})
	defer cli.Close()
	srv := NewServer(Options{Listen: "127.0.0.1:0", Client: cli})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start WebUI failed: %v", err)
	}
	defer srv.Stop()
	baseURL := strings.TrimRight(launchURL, "/")

	// 1. GET /api/v1/logs forwards all detailed logging query params while stripping token/ticket.
	resp, err := http.Get(baseURL + "/api/v1/logs?level=warn&minLevel=info&component=proxy&q=tls&limit=500&sinceSeq=10&token=strip&ticket=strip2")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/logs failed: resp=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()
	for _, want := range []string{"level=warn", "minLevel=info", "component=proxy", "q=tls", "limit=500", "sinceSeq=10"} {
		if !strings.Contains(gotLogsQuery, want) {
			t.Fatalf("expected %q in proxied /api/v1/logs query %q", want, gotLogsQuery)
		}
	}
	if gotLogsHasToken {
		t.Fatalf("expected token/ticket query params to be stripped before forwarding to Core")
	}

	// 2. DELETE /api/v1/logs enforces X-NH-Control, Origin, and Sec-Fetch-Site.
	delNoCtrl, _ := http.NewRequest(http.MethodDelete, baseURL+"/api/v1/logs", nil)
	rNoCtrl, err := http.DefaultClient.Do(delNoCtrl)
	if err != nil {
		t.Fatal(err)
	}
	_ = rNoCtrl.Body.Close()
	if rNoCtrl.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for DELETE /api/v1/logs without X-NH-Control, got %d", rNoCtrl.StatusCode)
	}

	delBadOrigin, _ := http.NewRequest(http.MethodDelete, baseURL+"/api/v1/logs", nil)
	delBadOrigin.Header.Set("X-NH-Control", "1")
	delBadOrigin.Header.Set("Origin", "http://evil.example")
	rBadOrigin, _ := http.DefaultClient.Do(delBadOrigin)
	_ = rBadOrigin.Body.Close()
	if rBadOrigin.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin DELETE /api/v1/logs, got %d", rBadOrigin.StatusCode)
	}

	delOk, _ := http.NewRequest(http.MethodDelete, baseURL+"/api/v1/logs", nil)
	delOk.Header.Set("X-NH-Control", "1")
	delOk.Header.Set("Origin", baseURL)
	delOk.Header.Set("Sec-Fetch-Site", "same-origin")
	rOk, err := http.DefaultClient.Do(delOk)
	if err != nil {
		t.Fatal(err)
	}
	_ = rOk.Body.Close()
	if rOk.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 for valid DELETE /api/v1/logs, got %d", rOk.StatusCode)
	}
	if !gotDeleteCalled.Load() || gotDeleteCtrlHdr != "1" {
		t.Fatalf("expected DELETE /api/v1/logs proxied with X-NH-Control=1, called=%v hdr=%q", gotDeleteCalled.Load(), gotDeleteCtrlHdr)
	}

	// 3. PATCH /api/v1/config with logLevel + logFileEnabled proxies cleanly.
	patchReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/api/v1/config", strings.NewReader(`{"logLevel":"debug","logFileEnabled":true}`))
	patchReq.Header.Set("X-NH-Control", "1")
	patchReq.Header.Set("Origin", baseURL)
	rPatch, err := http.DefaultClient.Do(patchReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = rPatch.Body.Close()
	if rPatch.StatusCode != http.StatusOK || !strings.Contains(gotPatchBody, `"logLevel":"debug"`) || !strings.Contains(gotPatchBody, `"logFileEnabled":true`) {
		t.Fatalf("unexpected PATCH /api/v1/config proxy result: status=%d body=%q", rPatch.StatusCode, gotPatchBody)
	}
}

func TestWebUIConfigInvalidBearerReturns401AndStrikes(t *testing.T) {
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer coreMock.Close()

	const tok = "valid-webui-token-2026-12345"
	srv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		AllowLAN:    true,
		RequireAuth: true,
		Token:       tok,
		Client:      client.New(client.Config{HTTPURL: coreMock.URL}),
	})
	handler, err := srv.buildHandler(NormalizeConfig(Config{
		Listen:      "0.0.0.0:35567",
		AllowLAN:    true,
		RequireAuth: true,
		Token:       tok,
	}), tok)
	if err != nil {
		t.Fatalf("buildHandler failed: %v", err)
	}

	// 1. Empty Authorization header returns minimal 200 OK discovery response.
	emptyReq := httptest.NewRequest(http.MethodGet, "http://192.0.2.1:35567/webui/config", nil)
	emptyReq.RemoteAddr = "192.0.2.77:51000"
	emptyRec := httptest.NewRecorder()
	handler.ServeHTTP(emptyRec, emptyReq)
	if emptyRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for empty Authorization on GET /webui/config, got %d (%s)", emptyRec.Code, emptyRec.Body.String())
	}
	var pubMin PublicConfig
	if err := json.Unmarshal(emptyRec.Body.Bytes(), &pubMin); err != nil {
		t.Fatalf("decode minimal PublicConfig: %v", err)
	}
	if !pubMin.RequireAuth || !pubMin.AuthActive || pubMin.Listen != "" || pubMin.AllowLAN {
		t.Fatalf("expected minimal redacted PublicConfig, got %+v", pubMin)
	}

	// 2. Non-empty invalid Authorization header returns 401 WEBUI_UNAUTHORIZED (not 200 OK)
	//    and records auth failure strikes until 429 RATE_LIMITED triggers.
	for i := 0; i < defaultAuthFailureLimit-1; i++ {
		badReq := httptest.NewRequest(http.MethodGet, "http://192.0.2.1:35567/webui/config", nil)
		badReq.RemoteAddr = "192.0.2.77:51001"
		badReq.Header.Set("Authorization", "Bearer rotated-stale-token")
		badRec := httptest.NewRecorder()
		handler.ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusUnauthorized || !strings.Contains(badRec.Body.String(), `"WEBUI_UNAUTHORIZED"`) {
			t.Fatalf("attempt %d: expected 401 WEBUI_UNAUTHORIZED for invalid Bearer token on GET /webui/config, got %d (%s)", i+1, badRec.Code, badRec.Body.String())
		}
	}
	// Limit-th invalid attempt triggers 429 RATE_LIMITED.
	limitReq := httptest.NewRequest(http.MethodGet, "http://192.0.2.1:35567/webui/config", nil)
	limitReq.RemoteAddr = "192.0.2.77:51002"
	limitReq.Header.Set("Authorization", "Bearer rotated-stale-token")
	limitRec := httptest.NewRecorder()
	handler.ServeHTTP(limitRec, limitReq)
	if limitRec.Code != http.StatusTooManyRequests || !strings.Contains(limitRec.Body.String(), `"RATE_LIMITED"`) {
		t.Fatalf("expected 429 RATE_LIMITED after repeated invalid tokens on GET /webui/config, got %d (%s)", limitRec.Code, limitRec.Body.String())
	}

	// 3. Valid Bearer token from a non-blocked client returns 200 OK with full PublicConfig.
	okReq := httptest.NewRequest(http.MethodGet, "http://192.0.2.1:35567/webui/config", nil)
	okReq.RemoteAddr = "192.0.2.88:52000"
	okReq.Header.Set("Authorization", "Bearer "+tok)
	okRec := httptest.NewRecorder()
	handler.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for valid Bearer token on GET /webui/config, got %d (%s)", okRec.Code, okRec.Body.String())
	}
	var pubFull PublicConfig
	if err := json.Unmarshal(okRec.Body.Bytes(), &pubFull); err != nil {
		t.Fatalf("decode full PublicConfig: %v", err)
	}
	if !pubFull.AllowLAN || !pubFull.RequireAuth || !pubFull.TokenConfigured || pubFull.Listen == "" {
		t.Fatalf("expected full PublicConfig for valid token, got %+v", pubFull)
	}
}

func TestWebUIUpdateCheckEndpointAuthAndPayload(t *testing.T) {
	mockRes := updater.CheckResult{
		CurrentVersion:  buildinfo.Version,
		LatestVersion:   "1.5.0",
		UpdateAvailable: true,
		ReleaseURL:      "https://github.com/Codfish789/NetworkHelper-TUI/releases/tag/v1.5.0",
		AssetName:       "nhctl-linux-amd64",
		SHA256Available: true,
	}

	// 1. Default loopback WebUI (no auth): GET /webui/update/check returns 200 JSON, POST returns 405, cross-origin returns 403.
	srv := NewServer(Options{Listen: "127.0.0.1:0"})
	srv.updateCheckFn = func(context.Context) (updater.CheckResult, error) { return mockRes, nil }
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer srv.Stop()
	baseURL := strings.TrimRight(launchURL, "/")

	cfgResp, err := http.Get(baseURL + "/webui/config")
	if err != nil || cfgResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /webui/config failed: resp=%v err=%v", cfgResp, err)
	}
	var pub PublicConfig
	_ = json.NewDecoder(cfgResp.Body).Decode(&pub)
	_ = cfgResp.Body.Close()
	if pub.Version != buildinfo.Version {
		t.Fatalf("expected PublicConfig.Version=%q, got %q", buildinfo.Version, pub.Version)
	}

	resp, err := http.Get(baseURL + "/webui/update/check")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /webui/update/check failed: resp=%v err=%v", resp, err)
	}
	var got updater.CheckResult
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decode update check response: %v", err)
	}
	_ = resp.Body.Close()
	if !got.UpdateAvailable || got.LatestVersion != "1.5.0" || !got.SHA256Available {
		t.Fatalf("unexpected update check JSON: %+v", got)
	}

	postReq, _ := http.NewRequest(http.MethodPost, baseURL+"/webui/update/check", strings.NewReader(`{}`))
	postReq.Header.Set("X-NH-Control", "1")
	postResp, err := http.DefaultClient.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST /webui/update/check, got %d", postResp.StatusCode)
	}

	badOriginReq, _ := http.NewRequest(http.MethodGet, baseURL+"/webui/update/check", nil)
	badOriginReq.Header.Set("Origin", "http://evil.example")
	badOriginResp, err := http.DefaultClient.Do(badOriginReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = badOriginResp.Body.Close()
	if badOriginResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin GET /webui/update/check, got %d", badOriginResp.StatusCode)
	}

	// 2. Auth-enabled WebUI: GET /webui/update/check requires valid Bearer token!
	const tok = "webui-update-check-secret-2026"
	srvAuth := NewServer(Options{Listen: "127.0.0.1:0", RequireAuth: true, Token: tok})
	srvAuth.updateCheckFn = func(context.Context) (updater.CheckResult, error) { return mockRes, nil }
	authURL, err := srvAuth.Start()
	if err != nil {
		t.Fatalf("Start auth server failed: %v", err)
	}
	defer srvAuth.Stop()
	authBase := strings.TrimRight(strings.Split(authURL, "#")[0], "/")

	unauthResp, err := http.Get(authBase + "/webui/update/check")
	if err != nil {
		t.Fatal(err)
	}
	unauthBody, _ := io.ReadAll(unauthResp.Body)
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(unauthBody), `"WEBUI_UNAUTHORIZED"`) {
		t.Fatalf("expected 401 WEBUI_UNAUTHORIZED for unauthenticated /webui/update/check, got %d (%s)", unauthResp.StatusCode, string(unauthBody))
	}

	authReq, _ := http.NewRequest(http.MethodGet, authBase+"/webui/update/check", nil)
	authReq.Header.Set("Authorization", "Bearer "+tok)
	authResp, err := http.DefaultClient.Do(authReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for authenticated /webui/update/check, got %d", authResp.StatusCode)
	}
}
