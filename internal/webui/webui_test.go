package webui

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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

	// Enabling requireAuth + static token (>=16 chars) over local loopback succeeds.
	const staticTok = "my-custom-static-token-2026"
	authPatch := bytes.NewBufferString(`{"requireAuth":true,"token":"` + staticTok + `"}`)
	req, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", authPatch)
	req.Header.Set("X-NH-Control", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /webui/config (enable auth) failed: resp=%v err=%v", resp, err)
	}
	rawResp, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(string(rawResp), staticTok) {
		t.Fatalf("raw token must never be echoed in PublicConfig response: %s", string(rawResp))
	}
	_ = srv.Stop()

	// Phase 2: Restart with auth enabled + static token -> authenticated PATCH can enable allowLan=true.
	loaded1, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig phase 1 failed: %v", err)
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
		t.Fatalf("Start with static token failed: %v", err)
	}
	if strings.Contains(u2, staticTok) {
		t.Fatalf("static token must not be printed in launch URL: %s", u2)
	}
	baseURL2 := strings.TrimRight(u2, "/")

	req2, _ := http.NewRequest(http.MethodPatch, baseURL2+"/webui/config", bytes.NewBufferString(`{"listen":"0.0.0.0:35599","allowLan":true,"requireAuth":true}`))
	req2.Header.Set("Authorization", "Bearer "+staticTok)
	req2.Header.Set("X-NH-Control", "1")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil || resp2.StatusCode != http.StatusOK {
		t.Fatalf("authenticated LAN PATCH failed: resp=%v err=%v", resp2, err)
	}
	var pub2 PublicConfig
	_ = json.NewDecoder(resp2.Body).Decode(&pub2)
	_ = resp2.Body.Close()
	if !pub2.AllowLAN || !pub2.RequireAuth || !pub2.TokenConfigured || !pub2.RestartRequired {
		t.Fatalf("unexpected updated PublicConfig: %+v", pub2)
	}
	_ = srv2.Stop()

	// Reload persisted config from disk and confirm all custom fields survived.
	loaded2, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig phase 2 failed: %v", err)
	}
	if loaded2.Listen != "0.0.0.0:35599" || !loaded2.AllowLAN || !loaded2.RequireAuth || loaded2.Token != staticTok {
		t.Fatalf("unexpected persisted config: %+v", loaded2)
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

	r1, err := http.Get(baseURL + "/api/v1/info")
	if err != nil || r1.StatusCode != http.StatusOK {
		t.Fatalf("v1 request failed: %v err=%v", r1, err)
	}
	_ = r1.Body.Close()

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

func TestWebUIV12HardeningGuards(t *testing.T) {
	dir := t.TempDir()

	// 1. LoadConfig rejects unknown JSON fields and trailing garbage.
	unknownCfg := filepath.Join(dir, "unknown.json")
	if err := os.WriteFile(unknownCfg, []byte(`{"require_auth":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(unknownCfg); err == nil {
		t.Fatalf("expected LoadConfig to reject unknown field 'require_auth'")
	}
	trailingCfg := filepath.Join(dir, "trailing.json")
	if err := os.WriteFile(trailingCfg, []byte(`{"listen":"127.0.0.1:35567"}{"extra":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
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
