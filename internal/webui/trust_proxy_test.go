package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrustProxyDefaultDisabledIgnoresHeaders(t *testing.T) {
	if DefaultConfig().TrustProxy {
		t.Fatalf("DefaultConfig().TrustProxy must default to false (fail-closed)")
	}

	srv := NewServer(Options{
		Listen:      "127.0.0.1:35567",
		AllowLAN:    false,
		TrustProxy:  false,
		RequireAuth: true,
		Token:       "0123456789abcdef0123456789abcdef",
	})
	h, err := srv.buildHandler(srv.savedCfg, srv.savedCfg.Token)
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}

	// 1. Default TrustProxy=false ignores X-Forwarded-Proto even from loopback.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/webui/config", nil)
	req.RemoteAddr = "127.0.0.1:41234"
	req.Host = "127.0.0.1:35567"
	req.Header.Set("Origin", "https://127.0.0.1:35567")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Authorization", "Bearer "+srv.savedCfg.Token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "FORBIDDEN_ORIGIN") {
		t.Fatalf("expected 403 FORBIDDEN_ORIGIN when TrustProxy=false, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Default TrustProxy=false rejects non-loopback Host even from loopback.
	reqHost := httptest.NewRequest(http.MethodGet, "http://nh.example.com/webui/config", nil)
	reqHost.RemoteAddr = "127.0.0.1:41235"
	reqHost.Host = "nh.example.com"
	reqHost.Header.Set("X-Forwarded-Proto", "https")
	recHost := httptest.NewRecorder()
	h.ServeHTTP(recHost, reqHost)
	if recHost.Code != http.StatusForbidden {
		t.Fatalf("expected 403 forbidden host when TrustProxy=false, got %d", recHost.Code)
	}

	// 3. Default TrustProxy=false ignores X-Forwarded-For in rate-limit clientKey even from loopback.
	reqXFF := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/webui/config", nil)
	reqXFF.RemoteAddr = "127.0.0.1:41236"
	reqXFF.Header.Set("X-Forwarded-For", "203.0.113.10")
	key, isLB := srv.authLimiter.clientKey(reqXFF, false)
	if key != "loopback" || !isLB {
		t.Fatalf("expected X-Forwarded-For to be ignored when trustProxy=false, got key=%q isLB=%v", key, isLB)
	}
}

func TestTrustProxyEnabledIgnoresSpoofedNonLoopbackPeer(t *testing.T) {
	srv := NewServer(Options{
		Listen:      "0.0.0.0:35567",
		AllowLAN:    true,
		TrustProxy:  true,
		RequireAuth: true,
		Token:       "0123456789abcdef0123456789abcdef",
	})
	h, err := srv.buildHandler(srv.savedCfg, srv.savedCfg.Token)
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}

	// Non-loopback peer spoofing X-Forwarded-Proto: https MUST STILL be rejected by sameHostOrigin.
	req := httptest.NewRequest(http.MethodGet, "http://nh.example.com/webui/config", nil)
	req.RemoteAddr = "198.51.100.20:54321"
	req.Host = "nh.example.com"
	req.Header.Set("Origin", "https://nh.example.com")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "203.0.113.77")
	req.Header.Set("Authorization", "Bearer "+srv.savedCfg.Token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "FORBIDDEN_ORIGIN") {
		t.Fatalf("expected spoofed X-Forwarded-Proto from non-loopback peer to be rejected, got %d: %s", rec.Code, rec.Body.String())
	}

	// Non-loopback peer spoofing X-Forwarded-For MUST STILL key by RemoteAddr, never XFF.
	key, isLB := srv.authLimiter.clientKey(req, true)
	if key != "198.51.100.20" || isLB {
		t.Fatalf("expected non-loopback peer to ignore spoofed XFF and key by 198.51.100.20, got key=%q isLB=%v", key, isLB)
	}

	// Non-loopback peer with AllowLAN=false MUST STILL be blocked by DNS rebinding Host guard.
	srvLoopback := NewServer(Options{
		Listen:      "127.0.0.1:35567",
		AllowLAN:    false,
		TrustProxy:  true,
		RequireAuth: true,
		Token:       "0123456789abcdef0123456789abcdef",
	})
	hLB, err := srvLoopback.buildHandler(srvLoopback.savedCfg, srvLoopback.savedCfg.Token)
	if err != nil {
		t.Fatalf("buildHandler(loopback): %v", err)
	}
	reqHost := httptest.NewRequest(http.MethodGet, "http://nh.example.com/webui/config", nil)
	reqHost.RemoteAddr = "198.51.100.20:54322"
	reqHost.Host = "nh.example.com"
	recHost := httptest.NewRecorder()
	hLB.ServeHTTP(recHost, reqHost)
	if recHost.Code != http.StatusForbidden {
		t.Fatalf("expected 403 forbidden host for non-loopback peer when AllowLAN=false, got %d", recHost.Code)
	}
}

func TestTrustProxyEnabledFromLoopbackHonorsProtoAndSeparatesRateLimitBuckets(t *testing.T) {
	token := "0123456789abcdef0123456789abcdef"
	srv := NewServer(Options{
		Listen:      "127.0.0.1:35567",
		AllowLAN:    false,
		TrustProxy:  true,
		RequireAuth: true,
		Token:       token,
	})
	h, err := srv.buildHandler(srv.savedCfg, token)
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}

	// 1. Loopback peer (IPv4 and IPv6) with X-Forwarded-Proto: https and matching https Origin passes.
	for _, tc := range []struct {
		remote string
		host   string
		origin string
	}{
		{"127.0.0.1:45001", "nh.example.com", "https://nh.example.com"},
		{"[::1]:45002", "nh.example.com:443", "https://nh.example.com"},
		{"127.0.0.1:45003", "nh.example.com:8443", "https://nh.example.com:8443"},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/webui/config", nil)
		req.RemoteAddr = tc.remote
		req.Host = tc.host
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-Forwarded-For", "203.0.113.10")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK for proxied HTTPS request (%+v), got %d: %s", tc, rec.Code, rec.Body.String())
		}
	}

	// 2. Mismatched scheme (http Origin while X-Forwarded-Proto is https) is rejected.
	reqBadScheme := httptest.NewRequest(http.MethodGet, "http://nh.example.com/webui/config", nil)
	reqBadScheme.RemoteAddr = "127.0.0.1:45004"
	reqBadScheme.Host = "nh.example.com"
	reqBadScheme.Header.Set("Origin", "http://nh.example.com")
	reqBadScheme.Header.Set("X-Forwarded-Proto", "https")
	reqBadScheme.Header.Set("Authorization", "Bearer "+token)
	recBadScheme := httptest.NewRecorder()
	h.ServeHTTP(recBadScheme, reqBadScheme)
	if recBadScheme.Code != http.StatusForbidden || !strings.Contains(recBadScheme.Body.String(), "FORBIDDEN_ORIGIN") {
		t.Fatalf("expected 403 FORBIDDEN_ORIGIN on scheme mismatch, got %d: %s", recBadScheme.Code, recBadScheme.Body.String())
	}

	// 3. Foreign host Origin is still rejected.
	reqForeign := httptest.NewRequest(http.MethodGet, "http://nh.example.com/webui/config", nil)
	reqForeign.RemoteAddr = "127.0.0.1:45005"
	reqForeign.Host = "nh.example.com"
	reqForeign.Header.Set("Origin", "https://evil.example.com")
	reqForeign.Header.Set("X-Forwarded-Proto", "https")
	reqForeign.Header.Set("Authorization", "Bearer "+token)
	recForeign := httptest.NewRecorder()
	h.ServeHTTP(recForeign, reqForeign)
	if recForeign.Code != http.StatusForbidden || !strings.Contains(recForeign.Body.String(), "FORBIDDEN_ORIGIN") {
		t.Fatalf("expected 403 FORBIDDEN_ORIGIN on foreign host, got %d: %s", recForeign.Code, recForeign.Body.String())
	}

	// 4. Rightmost non-loopback IP selection resists leading XFF spoofing and normalizes IPv6 /64.
	reqChain := httptest.NewRequest(http.MethodGet, "http://nh.example.com/webui/config", nil)
	reqChain.RemoteAddr = "[::1]:45006"
	reqChain.Header.Set("X-Forwarded-For", "1.2.3.4, 203.0.113.50, 127.0.0.1")
	if k, lb := srv.authLimiter.clientKey(reqChain, true); k != "203.0.113.50" || lb {
		t.Fatalf("expected rightmost non-loopback IP 203.0.113.50, got key=%q isLB=%v", k, lb)
	}
	reqV6 := httptest.NewRequest(http.MethodGet, "http://nh.example.com/webui/config", nil)
	reqV6.RemoteAddr = "127.0.0.1:45007"
	reqV6.Header.Set("X-Forwarded-For", "2001:db8:abcd:1::42")
	if k, lb := srv.authLimiter.clientKey(reqV6, true); k != "2001:db8:abcd:1::/64" || lb {
		t.Fatalf("expected IPv6 /64 bucket, got key=%q isLB=%v", k, lb)
	}

	// 5. Rate-limit isolation: exhausting failures for client A behind 127.0.0.1 locks out A (429) without locking out client B!
	for i := 0; i < defaultAuthFailureLimit; i++ {
		badReq := httptest.NewRequest(http.MethodGet, "http://nh.example.com/webui/config", nil)
		badReq.RemoteAddr = "127.0.0.1:45010"
		badReq.Host = "nh.example.com"
		badReq.Header.Set("X-Forwarded-Proto", "https")
		badReq.Header.Set("X-Forwarded-For", "203.0.113.10")
		badReq.Header.Set("Authorization", "Bearer wrong-token")
		badRec := httptest.NewRecorder()
		h.ServeHTTP(badRec, badReq)
		if i == defaultAuthFailureLimit-1 && badRec.Code != http.StatusTooManyRequests {
			t.Fatalf("expected client A to be rate limited on failure %d, got %d", i+1, badRec.Code)
		}
	}

	// Client A is blocked even with the valid token now.
	reqABlocked := httptest.NewRequest(http.MethodGet, "http://nh.example.com/webui/config", nil)
	reqABlocked.RemoteAddr = "127.0.0.1:45011"
	reqABlocked.Host = "nh.example.com"
	reqABlocked.Header.Set("X-Forwarded-Proto", "https")
	reqABlocked.Header.Set("X-Forwarded-For", "203.0.113.10")
	reqABlocked.Header.Set("Authorization", "Bearer "+token)
	recABlocked := httptest.NewRecorder()
	h.ServeHTTP(recABlocked, reqABlocked)
	if recABlocked.Code != http.StatusTooManyRequests {
		t.Fatalf("expected client A to stay blocked (429), got %d", recABlocked.Code)
	}

	// Client B behind the exact same local reverse proxy MUST still succeed (200 OK).
	reqB := httptest.NewRequest(http.MethodGet, "http://nh.example.com/webui/config", nil)
	reqB.RemoteAddr = "127.0.0.1:45012"
	reqB.Host = "nh.example.com"
	reqB.Header.Set("X-Forwarded-Proto", "https")
	reqB.Header.Set("X-Forwarded-For", "203.0.113.20")
	reqB.Header.Set("Authorization", "Bearer "+token)
	recB := httptest.NewRecorder()
	h.ServeHTTP(recB, reqB)
	if recB.Code != http.StatusOK {
		t.Fatalf("expected client B behind local reverse proxy NOT to share client A's lockout, got %d: %s", recB.Code, recB.Body.String())
	}
}

func TestWebUIConfigTrustProxyPatchAndUnauthGuard(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "webui.json")
	srv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		AllowLAN:    false,
		TrustProxy:  false,
		RequireAuth: true,
		ConfigPath:  cfgPath,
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
	tok := parts[1]

	// Authenticated PATCH enables trustProxy and persists to webui.json.
	patchReq, _ := http.NewRequest(http.MethodPatch, baseURL+"/webui/config", bytes.NewBufferString(`{"trustProxy":true}`))
	patchReq.Header.Set("Authorization", "Bearer "+tok)
	patchReq.Header.Set("Content-Type", "application/json")
	patchReq.Header.Set("X-NH-Control", "1")
	patchResp, err := http.DefaultClient.Do(patchReq)
	if err != nil {
		t.Fatalf("PATCH /webui/config: %v", err)
	}
	if patchResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", patchResp.StatusCode)
	}
	var pub PublicConfig
	if err := json.NewDecoder(patchResp.Body).Decode(&pub); err != nil {
		t.Fatalf("decode PATCH response: %v", err)
	}
	_ = patchResp.Body.Close()
	if !pub.TrustProxy || !pub.RestartRequired {
		t.Fatalf("expected trustProxy=true and restartRequired=true, got %+v", pub)
	}

	reloaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !reloaded.TrustProxy {
		t.Fatalf("expected persisted TrustProxy=true, got %+v", reloaded)
	}

	// Unauthenticated loopback server must reject PATCH {"trustProxy": true} with 403 FORBIDDEN_UNAUTH_CHANGE.
	unauthSrv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		AllowLAN:    false,
		TrustProxy:  false,
		RequireAuth: false,
		ConfigPath:  filepath.Join(t.TempDir(), "webui.json"),
	})
	unauthURL, err := unauthSrv.Start()
	if err != nil {
		t.Fatalf("Start unauth WebUI: %v", err)
	}
	defer unauthSrv.Stop()

	reqUnauth, _ := http.NewRequest(http.MethodPatch, strings.TrimRight(unauthURL, "/")+"/webui/config", bytes.NewBufferString(`{"trustProxy":true}`))
	reqUnauth.Header.Set("Content-Type", "application/json")
	reqUnauth.Header.Set("X-NH-Control", "1")
	respUnauth, err := http.DefaultClient.Do(reqUnauth)
	if err != nil {
		t.Fatalf("unauth PATCH: %v", err)
	}
	defer respUnauth.Body.Close()
	if respUnauth.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 FORBIDDEN_UNAUTH_CHANGE for unauth trustProxy PATCH, got %d", respUnauth.StatusCode)
	}
}
