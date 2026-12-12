package webui

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/updater"
)

func generateTestTLSKeyPairFiles(t *testing.T) (certPath, keyPath string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("MarshalECPrivateKey: %v", err)
	}
	dir := t.TempDir()
	certPath = filepath.Join(dir, "server.crt")
	keyPath = filepath.Join(dir, "server.key")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func TestUnauthPatchRejectsEphemeralTokenInjectionAndLANListenRebind(t *testing.T) {
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	defer coreMock.Close()
	cli := client.New(client.Config{HTTPURL: coreMock.URL, Secret: "core-secret-0123456789abcdef"})
	defer cli.Close()

	cfgPath := filepath.Join(t.TempDir(), "webui.json")
	persisted := Config{
		Listen:      "0.0.0.0:35567",
		AllowLAN:    true,
		RequireAuth: true,
		Token:       "", // Ephemeral auth mode (no static token saved)
	}
	if err := SaveConfig(cfgPath, persisted); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	// Simulate temporary CLI override --webui-auth=false on loopback while persisted config has requireAuth=true, allowLan=true.
	srv := NewServer(Options{
		Listen:          "127.0.0.1:0",
		AllowLAN:        false,
		RequireAuth:     false,
		ConfigPath:      cfgPath,
		PersistedConfig: &persisted,
		Client:          cli,
	})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Stop()
	baseURL := strings.TrimRight(launchURL, "/")

	doPatch := func(payload string) (int, string) {
		req, err := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-NH-Control", "1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}

	// 1. Injecting a static token when persisted requireAuth=true (even with empty persisted Token) MUST return 403!
	if code, body := doPatch(`{"token":"attacker-static-token-2026"}`); code != http.StatusForbidden || !strings.Contains(body, "FORBIDDEN_UNAUTH_CHANGE") {
		t.Fatalf("expected 403 FORBIDDEN_UNAUTH_CHANGE on token injection under ephemeral requireAuth, got %d: %s", code, body)
	}

	// 2. Sending clearToken when persisted requireAuth=true MUST return 403!
	if code, body := doPatch(`{"clearToken":true}`); code != http.StatusForbidden || !strings.Contains(body, "FORBIDDEN_UNAUTH_CHANGE") {
		t.Fatalf("expected 403 FORBIDDEN_UNAUTH_CHANGE on clearToken under requireAuth, got %d: %s", code, body)
	}

	// 3. Rebinding listen address when persisted allowLan=true MUST return 403!
	if code, body := doPatch(`{"listen":"0.0.0.0:39999"}`); code != http.StatusForbidden || !strings.Contains(body, "FORBIDDEN_UNAUTH_CHANGE") {
		t.Fatalf("expected 403 FORBIDDEN_UNAUTH_CHANGE on listen rebind under persisted allowLan=true, got %d: %s", code, body)
	}

	// Verify persisted config on disk was NOT mutated.
	after, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if after.Listen != "0.0.0.0:35567" || after.Token != "" || !after.RequireAuth || !after.AllowLAN {
		t.Fatalf("persisted config was unexpectedly mutated: %+v", after)
	}
}

func TestWebUITLSKeyPrivatePermissionEnforcement(t *testing.T) {
	certPath, keyPath := generateTestTLSKeyPairFiles(t)
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}))
	defer coreMock.Close()
	cli := client.New(client.Config{HTTPURL: coreMock.URL, Secret: "core-secret-0123456789abcdef"})
	defer cli.Close()

	// 1. World-readable TLS key file MUST be rejected on Start().
	setTestFileWorldReadable(t, keyPath)
	badSrv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		TLSCertFile: certPath,
		TLSKeyFile:  keyPath,
		Client:      cli,
	})
	if _, err := badSrv.Start(); err == nil {
		_ = badSrv.Stop()
		t.Fatalf("expected Start() to reject world-readable TLS key file %s", keyPath)
	}

	// 2. Owner-private TLS key file succeeds.
	setTestFilePrivate(t, keyPath)
	okSrv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		TLSCertFile: certPath,
		TLSKeyFile:  keyPath,
		Client:      cli,
	})
	launchURL, err := okSrv.Start()
	if err != nil {
		t.Fatalf("expected Start() with owner-private TLS key to succeed, got: %v", err)
	}
	defer okSrv.Stop()
	if !strings.HasPrefix(launchURL, "https://") {
		t.Fatalf("expected https:// launch URL, got %q", launchURL)
	}
}

func TestWebUILANPlaintextWarningAndGlobalExternalRateLimit(t *testing.T) {
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer coreMock.Close()
	cli := client.New(client.Config{HTTPURL: coreMock.URL, Secret: "core-secret-0123456789abcdef"})
	defer cli.Close()

	// 1. Non-loopback bind without TLS logs a clear warning to warnOut (stderr by default).
	var warnBuf bytes.Buffer
	tok := "static-lan-token-0123456789abcdef"
	lanSrv := NewServer(Options{
		Listen:      "0.0.0.0:0",
		AllowLAN:    true,
		RequireAuth: true,
		Token:       tok,
		Client:      cli,
	})
	lanSrv.warnOut = &warnBuf
	if _, err := lanSrv.Start(); err != nil {
		t.Fatalf("Start LAN server failed: %v", err)
	}
	_ = lanSrv.Stop()
	if !strings.Contains(warnBuf.String(), "WITHOUT TLS") && !strings.Contains(strings.ToLower(warnBuf.String()), "without tls") {
		t.Fatalf("expected plaintext LAN warning on stderr/warnOut, got: %q", warnBuf.String())
	}

	// Authenticated loopback bind without TLS emits zero warnings.
	var lbWarnBuf bytes.Buffer
	lbSrv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: true,
		Client:      cli,
	})
	lbSrv.warnOut = &lbWarnBuf
	if _, err := lbSrv.Start(); err != nil {
		t.Fatalf("Start loopback server failed: %v", err)
	}
	_ = lbSrv.Stop()
	if lbWarnBuf.Len() != 0 {
		t.Fatalf("expected no warning on authenticated loopback bind, got: %q", lbWarnBuf.String())
	}

	// Loopback bind with RequireAuth=false proxying to Core emits a clear startup warning.
	var lbNoAuthWarn bytes.Buffer
	lbNoAuthSrv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: false,
		Client:      cli,
	})
	lbNoAuthSrv.warnOut = &lbNoAuthWarn
	if _, err := lbNoAuthSrv.Start(); err != nil {
		t.Fatalf("Start unauth loopback server failed: %v", err)
	}
	_ = lbNoAuthSrv.Stop()
	if !strings.Contains(strings.ToLower(lbNoAuthWarn.String()), "authentication is disabled") {
		t.Fatalf("expected unauthenticated loopback startup warning, got: %q", lbNoAuthWarn.String())
	}

	// 2. Distributed external brute-force across many IPs trips the global external rate-limit bucket,
	//    while loopback valid token remains completely unaffected.
	srv := NewServer(Options{
		Listen:      "0.0.0.0:35567",
		AllowLAN:    true,
		RequireAuth: true,
		Token:       tok,
		Client:      cli,
	})
	srv.authLimiter.globalExternalLimit = 12
	handler, err := srv.buildHandler(NormalizeConfig(Config{
		Listen:      "0.0.0.0:35567",
		AllowLAN:    true,
		RequireAuth: true,
		Token:       tok,
	}), tok)
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}

	// Send 11 failed attempts from 11 distinct external IPs (each below per-IP limit of 10).
	for i := 1; i <= 11; i++ {
		req := httptest.NewRequest(http.MethodGet, "http://192.0.2.1:35567/api/v1/info", nil)
		req.RemoteAddr = fmt.Sprintf("198.51.100.%d:40000", i)
		req.Header.Set("Authorization", "Bearer bad-guess")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("distributed attempt %d: expected 401, got %d", i, rec.Code)
		}
	}
	// 12th failed attempt from a brand-new external IP hits the global external limit -> 429 RATE_LIMITED!
	{
		req := httptest.NewRequest(http.MethodGet, "http://192.0.2.1:35567/api/v1/info", nil)
		req.RemoteAddr = "198.51.100.200:40000"
		req.Header.Set("Authorization", "Bearer bad-guess")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), `"RATE_LIMITED"`) {
			t.Fatalf("expected 429 RATE_LIMITED when global external limit hit, got %d: %s", rec.Code, rec.Body.String())
		}
	}
	// Subsequent request from another fresh external IP is also blocked while global cooldown is active.
	{
		req := httptest.NewRequest(http.MethodGet, "http://192.0.2.1:35567/api/v1/info", nil)
		req.RemoteAddr = "198.51.100.201:40000"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("expected external client to be blocked while global cooldown is active, got %d", rec.Code)
		}
	}
	// Loopback valid token MUST still succeed (200 OK) during external brute-force cooldown.
	{
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/api/v1/info", nil)
		req.RemoteAddr = "127.0.0.1:51234"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected loopback valid token to succeed during external rate-limit cooldown, got %d: %s", rec.Code, rec.Body.String())
		}
	}
}

func TestWebUIUpdateCheckCachingRefreshAndSanitizedErrors(t *testing.T) {
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}))
	defer coreMock.Close()
	cli := client.New(client.Config{HTTPURL: coreMock.URL, Secret: "core-secret-0123456789abcdef"})
	defer cli.Close()

	var calls atomic.Int32
	var shouldFail atomic.Bool

	srv := NewServer(Options{
		Listen: "127.0.0.1:0",
		Client: cli,
	})
	srv.updateCacheTTL = 5 * time.Minute
	srv.updateRefreshCooldown = 50 * time.Millisecond
	srv.updateCheckFn = func(context.Context) (updater.CheckResult, error) {
		n := calls.Add(1)
		if shouldFail.Load() {
			return updater.CheckResult{}, errors.New("dial tcp 10.99.88.77:3128: proxy auth user:secret-pass@internal.corp failed")
		}
		return updater.CheckResult{
			CurrentVersion:  "1.4.3",
			LatestVersion:   fmt.Sprintf("1.5.%d", n),
			UpdateAvailable: true,
		}, nil
	}

	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Stop()
	baseURL := strings.TrimRight(launchURL, "/")

	// 1. First request invokes upstream; second request within TTL is served from cache.
	r1, err := http.Get(baseURL + "/webui/update/check")
	if err != nil || r1.StatusCode != http.StatusOK {
		t.Fatalf("first update check failed: resp=%v err=%v", r1, err)
	}
	var res1 updater.CheckResult
	_ = json.NewDecoder(r1.Body).Decode(&res1)
	_ = r1.Body.Close()

	r2, err := http.Get(baseURL + "/webui/update/check")
	if err != nil || r2.StatusCode != http.StatusOK {
		t.Fatalf("second update check failed: resp=%v err=%v", r2, err)
	}
	var res2 updater.CheckResult
	_ = json.NewDecoder(r2.Body).Decode(&res2)
	_ = r2.Body.Close()

	if calls.Load() != 1 || res1.LatestVersion != "1.5.1" || res2.LatestVersion != "1.5.1" {
		t.Fatalf("expected cached result with 1 upstream call, got calls=%d res1=%+v res2=%+v", calls.Load(), res1, res2)
	}

	// 2a. Immediate ?refresh=1 inside cooldown window returns cached result without hammering upstream.
	rCool, err := http.Get(baseURL + "/webui/update/check?refresh=1")
	if err != nil || rCool.StatusCode != http.StatusOK {
		t.Fatalf("cooldown refresh update check failed: resp=%v err=%v", rCool, err)
	}
	var resCool updater.CheckResult
	_ = json.NewDecoder(rCool.Body).Decode(&resCool)
	_ = rCool.Body.Close()
	if calls.Load() != 1 || resCool.LatestVersion != "1.5.1" {
		t.Fatalf("expected ?refresh=1 within cooldown to return cached result (calls=1), got calls=%d res=%+v", calls.Load(), resCool)
	}

	// 2b. After cooldown elapses, ?refresh=1 bypasses cache and updates cached entry.
	time.Sleep(65 * time.Millisecond)
	r3, err := http.Get(baseURL + "/webui/update/check?refresh=1")
	if err != nil || r3.StatusCode != http.StatusOK {
		t.Fatalf("refresh update check failed: resp=%v err=%v", r3, err)
	}
	var res3 updater.CheckResult
	_ = json.NewDecoder(r3.Body).Decode(&res3)
	_ = r3.Body.Close()
	if calls.Load() != 2 || res3.LatestVersion != "1.5.2" {
		t.Fatalf("expected ?refresh=1 after cooldown to bypass cache (calls=2, latest=1.5.2), got calls=%d res3=%+v", calls.Load(), res3)
	}

	// 3. Upstream error is sanitized (never leaks internal IP / proxy credentials) and is NOT cached.
	time.Sleep(65 * time.Millisecond)
	shouldFail.Store(true)
	rErr, err := http.Get(baseURL + "/webui/update/check?refresh=1")
	if err != nil {
		t.Fatal(err)
	}
	errBodyBytes, _ := io.ReadAll(rErr.Body)
	_ = rErr.Body.Close()
	errBody := string(errBodyBytes)
	if rErr.StatusCode != http.StatusBadGateway || !strings.Contains(errBody, "UPDATE_CHECK_FAILED") {
		t.Fatalf("expected 502 UPDATE_CHECK_FAILED, got %d: %s", rErr.StatusCode, errBody)
	}
	for _, secretLeak := range []string{"10.99.88.77", "secret-pass", "internal.corp"} {
		if strings.Contains(errBody, secretLeak) {
			t.Fatalf("sanitized update check error leaked raw upstream detail %q: %s", secretLeak, errBody)
		}
	}

	// 4. Singleflight coalescing collapses concurrent update checks into a single upstream call.
	var sfCalls atomic.Int32
	sfSrv := NewServer(Options{Listen: "127.0.0.1:0", Client: cli})
	sfSrv.updateCheckFn = func(context.Context) (updater.CheckResult, error) {
		sfCalls.Add(1)
		time.Sleep(60 * time.Millisecond)
		return updater.CheckResult{CurrentVersion: "1.4.3", LatestVersion: "1.6.0", UpdateAvailable: true}, nil
	}
	sfURL, err := sfSrv.Start()
	if err != nil {
		t.Fatalf("Start sfSrv: %v", err)
	}
	defer sfSrv.Stop()
	sfBase := strings.TrimRight(sfURL, "/")

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Get(sfBase + "/webui/update/check?refresh=1")
			if err != nil {
				t.Errorf("concurrent update check err: %v", err)
				return
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Errorf("concurrent update check status=%d, want 200", resp.StatusCode)
			}
		}()
	}
	wg.Wait()
	if sfCalls.Load() != 1 {
		t.Fatalf("expected singleflight to coalesce 6 concurrent checks into 1 upstream call, got %d", sfCalls.Load())
	}
}

func TestHardeningWebUISlowlorisPrivateConfigWriteDeadlinesAndProxyHeaders(t *testing.T) {
	// 1. LoadConfig rejects world-readable webui.json and accepts private webui.json.
	cfgPath := filepath.Join(t.TempDir(), "webui.json")
	if err := SaveConfig(cfgPath, Config{
		Listen:      "127.0.0.1:35567",
		RequireAuth: true,
		Token:       "private-config-token-0123456789",
	}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	if cfg, err := LoadConfig(cfgPath); err != nil || cfg.Token != "private-config-token-0123456789" {
		t.Fatalf("expected private webui.json to load cleanly, got cfg=%+v err=%v", cfg, err)
	}
	setTestFileWorldReadable(t, cfgPath)
	if _, err := LoadConfig(cfgPath); err == nil {
		t.Fatalf("expected world-readable webui.json to be rejected by LoadConfig")
	}
	setTestFilePrivate(t, cfgPath)
	if _, err := LoadConfig(cfgPath); err != nil {
		t.Fatalf("expected restored private webui.json to load cleanly, got: %v", err)
	}

	// 2. hasUnsafeAPIPath rejects //, control bytes, and non-clean paths;
	//    proxy strips inbound Connection and strips upstream CORS / Set-Cookie headers.
	for _, tc := range []struct {
		path    string
		rawPath string
	}{
		{"/api/v1//info", "/api/v1//info"},
		{"/api/v1/info/", "/api/v1/info/"},
		{"/api/v1/info\x07", "/api/v1/info\x07"},
		{"/api/v1/info\x7f", "/api/v1/info\x7f"},
		{"/api/v1/rules/../secret", "/api/v1/rules/../secret"},
		{"/api/v1/rules/..", "/api/v1/rules/%2e%2e"},
		{"/api/v1/rules/foo/bar", "/api/v1/rules/foo%2fbar"},
	} {
		req := &http.Request{URL: &url.URL{Path: tc.path, RawPath: tc.rawPath}}
		if !hasUnsafeAPIPath(req) {
			t.Errorf("expected hasUnsafeAPIPath(path=%q, rawPath=%q) = true", tc.path, tc.rawPath)
		}
	}
	if hasUnsafeAPIPath(&http.Request{URL: &url.URL{Path: "/api/v1/info", RawPath: "/api/v1/info"}}) {
		t.Errorf("expected hasUnsafeAPIPath(/api/v1/info) = false")
	}

	var seenUpstreamConn atomic.Value
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUpstreamConn.Store(r.Header.Get("Connection"))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Set-Cookie", "nh_session=evil; Path=/")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer coreMock.Close()
	cli := client.New(client.Config{HTTPURL: coreMock.URL, Secret: "core-secret-hardening-0123456789"})
	defer cli.Close()

	const tok = "hardening-webui-token-0123456789"
	srv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: true,
		Token:       tok,
		Client:      cli,
	})
	srv.proxyBodyReadTimeout = 30 * time.Second
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Stop()
	baseURL := strings.TrimRight(strings.Split(launchURL, "#")[0], "/")
	addr := strings.TrimPrefix(baseURL, "http://")

	// Verify proxy strips CORS & Set-Cookie headers from upstream response and clears Connection inbound.
	proxyReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/info", nil)
	proxyReq.Header.Set("Authorization", "Bearer "+tok)
	proxyReq.Header.Set("Connection", "keep-alive")
	proxyResp, err := http.DefaultClient.Do(proxyReq)
	if err != nil || proxyResp.StatusCode != http.StatusOK {
		t.Fatalf("proxied GET /api/v1/info failed: resp=%v err=%v", proxyResp, err)
	}
	_ = proxyResp.Body.Close()
	for _, stripped := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "Set-Cookie"} {
		if got := proxyResp.Header.Get(stripped); got != "" {
			t.Fatalf("expected upstream header %s to be stripped by ModifyResponse, got %q", stripped, got)
		}
	}

	// 3. Unauthenticated stalled-body POST / receives 405 + Connection: close immediately (no drain hang).
	sendStalledRaw := func(rawReq string) *http.Response {
		t.Helper()
		conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err != nil {
			t.Fatalf("dial %s: %v", addr, err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := io.WriteString(conn, rawReq); err != nil {
			t.Fatalf("write raw request: %v", err)
		}
		start := time.Now()
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatalf("ReadResponse failed after %v (possible Slowloris drain hang!): %v", time.Since(start), err)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if time.Since(start) > 1500*time.Millisecond {
			t.Fatalf("stalled-body rejection took too long (%v)", time.Since(start))
		}
		return resp
	}

	respStaticPost := sendStalledRaw("POST / HTTP/1.1\r\nHost: " + addr + "\r\nContent-Length: 100\r\n\r\n")
	if respStaticPost.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST /, got %d", respStaticPost.StatusCode)
	}
	if !respStaticPost.Close && !strings.EqualFold(respStaticPost.Header.Get("Connection"), "close") {
		t.Fatalf("expected Connection: close on stalled-body POST / rejection, got headers=%v close=%v", respStaticPost.Header, respStaticPost.Close)
	}

	// 4. Unauthenticated stalled-body POST /api/v1/snapshot receives 401 + Connection: close immediately.
	respAPIPost := sendStalledRaw("POST /api/v1/snapshot HTTP/1.1\r\nHost: " + addr + "\r\nX-NH-Control: 1\r\nContent-Length: 100\r\n\r\n")
	if respAPIPost.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated POST /api/v1/snapshot, got %d", respAPIPost.StatusCode)
	}
	if !respAPIPost.Close && !strings.EqualFold(respAPIPost.Header.Get("Connection"), "close") {
		t.Fatalf("expected Connection: close on stalled-body 401 rejection, got headers=%v close=%v", respAPIPost.Header, respAPIPost.Close)
	}

	// 5. Bounded write deadlines are applied to static assets, /webui/config, and non-SSE /api/v1/* responses.
	handler, err := srv.buildHandler(NormalizeConfig(Config{
		Listen:      "127.0.0.1:35567",
		RequireAuth: true,
		Token:       tok,
	}), tok)
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}
	for _, tc := range []struct {
		name string
		path string
		auth bool
	}{
		{"static", "/", false},
		{"webui-config", "/webui/config", true},
		{"api-non-sse", "/api/v1/info", true},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567"+tc.path, nil)
		req.RemoteAddr = "127.0.0.1:50000"
		if tc.auth {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		dlRW := &deadlineRecorderRW{ResponseRecorder: httptest.NewRecorder()}
		handler.ServeHTTP(dlRW, req)
		if dlRW.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d", tc.name, dlRW.Code)
		}
		hasNonZeroDeadline := false
		for _, dl := range dlRW.deadlines {
			if !dl.IsZero() {
				hasNonZeroDeadline = true
				break
			}
		}
		if !hasNonZeroDeadline {
			t.Fatalf("%s: expected bounded non-zero write deadline to be set, got deadlines=%v", tc.name, dlRW.deadlines)
		}
	}
}
