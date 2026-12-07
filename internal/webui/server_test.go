package webui

import (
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
	"os"
	"path/filepath"
	"strings"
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

	// Loopback bind without TLS does NOT emit the LAN plaintext warning.
	var lbWarnBuf bytes.Buffer
	lbSrv := NewServer(Options{
		Listen: "127.0.0.1:0",
		Client: cli,
	})
	lbSrv.warnOut = &lbWarnBuf
	if _, err := lbSrv.Start(); err != nil {
		t.Fatalf("Start loopback server failed: %v", err)
	}
	_ = lbSrv.Stop()
	if lbWarnBuf.Len() != 0 {
		t.Fatalf("expected no plaintext LAN warning on loopback bind, got: %q", lbWarnBuf.String())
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

	// 2. ?refresh=1 bypasses cache and updates cached entry.
	r3, err := http.Get(baseURL + "/webui/update/check?refresh=1")
	if err != nil || r3.StatusCode != http.StatusOK {
		t.Fatalf("refresh update check failed: resp=%v err=%v", r3, err)
	}
	var res3 updater.CheckResult
	_ = json.NewDecoder(r3.Body).Decode(&res3)
	_ = r3.Body.Close()
	if calls.Load() != 2 || res3.LatestVersion != "1.5.2" {
		t.Fatalf("expected ?refresh=1 to bypass cache (calls=2, latest=1.5.2), got calls=%d res3=%+v", calls.Load(), res3)
	}

	// 3. Upstream error is sanitized (never leaks internal IP / proxy credentials) and is NOT cached.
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
}
