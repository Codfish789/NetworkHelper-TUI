package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
)

func TestPhase5BasePathValidationAndRouting(t *testing.T) {
	// 1. ValidateBasePath unit checks
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"/", ""},
		{"/nh", "/nh"},
		{"/nh/", "/nh"},
		{"/apps/network_helper-1/", "/apps/network_helper-1"},
	} {
		got, err := ValidateBasePath(tc.raw)
		if err != nil || got != tc.want {
			t.Fatalf("ValidateBasePath(%q): got=%q want=%q err=%v", tc.raw, got, tc.want, err)
		}
	}
	for _, bad := range []string{
		"nh",
		"//nh",
		"/nh//sub",
		"/nh/../other",
		"/..",
		"/nh/./sub",
		"/nh?x=1",
		"/nh space",
		"/nh\r\n",
		"/" + strings.Repeat("a", 65),
	} {
		if _, err := ValidateBasePath(bad); err == nil {
			t.Fatalf("expected ValidateBasePath to reject %q", bad)
		}
	}

	// 2. Mock Core server verifying Cookie is stripped and path is cleanly stripped of basePath
	var coreSawPath, coreSawCookie string
	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreSawPath = r.URL.Path
		coreSawCookie = r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"configVersion":7,"info":{"version":"1.9.0"}}`))
	}))
	defer mockCore.Close()

	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	defer cli.Close()

	tok := "phase5-static-token-0123456789ab"
	srv := NewServer(Options{
		Listen:      "127.0.0.1:35567",
		BasePath:    "/nh/",
		RequireAuth: true,
		Token:       tok,
		Client:      cli,
	})
	h, err := srv.buildHandler(srv.savedCfg, tok)
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}

	// Bare /nh redirects to /nh/
	reqBare := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/nh", nil)
	reqBare.Host = "127.0.0.1:35567"
	recBare := httptest.NewRecorder()
	h.ServeHTTP(recBare, reqBare)
	if recBare.Code != http.StatusFound || recBare.Header().Get("Location") != "/nh/" {
		t.Fatalf("expected 302 -> /nh/, got %d loc=%q", recBare.Code, recBare.Header().Get("Location"))
	}

	// /nh/ serves index.html with data-base-path="/nh", relative assets, and zero inline <script>
	reqIdx := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/nh/", nil)
	reqIdx.Host = "127.0.0.1:35567"
	recIdx := httptest.NewRecorder()
	h.ServeHTTP(recIdx, reqIdx)
	body := recIdx.Body.String()
	if recIdx.Code != http.StatusOK || !strings.Contains(body, `data-base-path="/nh"`) {
		t.Fatalf("expected 200 index.html with data-base-path=\"/nh\", got %d", recIdx.Code)
	}
	for _, rel := range []string{`href="./styles.css"`, `src="./i18n.js"`, `src="./api.js"`, `src="./backup.js"`, `src="./app.js"`, `src="./views_core.js"`, `src="./views_ops.js"`, `src="./modals.js"`} {
		if !strings.Contains(body, rel) {
			t.Fatalf("index.html missing relative asset %s", rel)
		}
	}
	if strings.Contains(body, "<script>") {
		t.Fatalf("index.html must contain ZERO inline <script> tags")
	}

	// Static asset under /nh/styles.css serves 200
	reqCSS := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/nh/styles.css", nil)
	reqCSS.Host = "127.0.0.1:35567"
	recCSS := httptest.NewRecorder()
	h.ServeHTTP(recCSS, reqCSS)
	if recCSS.Code != http.StatusOK {
		t.Fatalf("expected 200 for /nh/styles.css, got %d", recCSS.Code)
	}

	// Requests outside /nh return 404
	reqOutside := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/api/v1/snapshot", nil)
	reqOutside.Host = "127.0.0.1:35567"
	reqOutside.Header.Set("Authorization", "Bearer "+tok)
	recOutside := httptest.NewRecorder()
	h.ServeHTTP(recOutside, reqOutside)
	if recOutside.Code != http.StatusNotFound {
		t.Fatalf("expected 404 outside configured basePath, got %d", recOutside.Code)
	}

	// Path traversal under /nh/api/v1/%2e%2e/secret is rejected with 400
	reqTrav := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/nh/api/v1/%2e%2e/secret", nil)
	reqTrav.Host = "127.0.0.1:35567"
	reqTrav.Header.Set("Authorization", "Bearer "+tok)
	recTrav := httptest.NewRecorder()
	h.ServeHTTP(recTrav, reqTrav)
	if recTrav.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 INVALID_PATH on encoded traversal under basePath, got %d: %s", recTrav.Code, recTrav.Body.String())
	}

	// Authenticated /nh/api/v1/snapshot proxies cleanly to Core /api/v1/snapshot
	reqAPI := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/nh/api/v1/snapshot", nil)
	reqAPI.Host = "127.0.0.1:35567"
	reqAPI.Header.Set("Authorization", "Bearer "+tok)
	recAPI := httptest.NewRecorder()
	h.ServeHTTP(recAPI, reqAPI)
	if recAPI.Code != http.StatusOK || coreSawPath != "/api/v1/snapshot" || coreSawCookie != "" {
		t.Fatalf("expected proxied 200 to /api/v1/snapshot, got code=%d path=%q cookie=%q", recAPI.Code, coreSawPath, coreSawCookie)
	}
}

func TestPhase5XForwardedPrefixHonoredOnlyWhenTrusted(t *testing.T) {
	tok := "phase5-proxy-token-0123456789abc"
	srv := NewServer(Options{
		Listen:      "127.0.0.1:35567",
		TrustProxy:  true,
		RequireAuth: true,
		Token:       tok,
	})
	h, err := srv.buildHandler(srv.savedCfg, tok)
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}

	// 1. Valid X-Forwarded-Prefix from loopback proxy injects data-base-path and cookie Path
	req := httptest.NewRequest(http.MethodGet, "http://nh.example.com/", nil)
	req.RemoteAddr = "127.0.0.1:41001"
	req.Host = "nh.example.com"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Prefix", "/proxy/nh/")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `data-base-path="/proxy/nh"`) {
		t.Fatalf("expected X-Forwarded-Prefix data-base-path=\"/proxy/nh\", got %d", rec.Code)
	}

	// 2. Login behind trusted HTTPS reverse proxy sets Secure + HttpOnly + SameSite=Strict + Path=/proxy/nh
	reqLogin := httptest.NewRequest(http.MethodPost, "http://nh.example.com/webui/login", strings.NewReader(`{"token":"`+tok+`"}`))
	reqLogin.RemoteAddr = "127.0.0.1:41002"
	reqLogin.Host = "nh.example.com"
	reqLogin.Header.Set("Origin", "https://nh.example.com")
	reqLogin.Header.Set("X-Forwarded-Proto", "https")
	reqLogin.Header.Set("X-Forwarded-Prefix", "/proxy/nh")
	reqLogin.Header.Set("X-NH-Control", "1")
	recLogin := httptest.NewRecorder()
	h.ServeHTTP(recLogin, reqLogin)
	if recLogin.Code != http.StatusOK {
		t.Fatalf("expected 200 on proxied login, got %d: %s", recLogin.Code, recLogin.Body.String())
	}
	setCookie := recLogin.Header().Get("Set-Cookie")
	for _, want := range []string{"nh_webui_session=", "Path=/proxy/nh", "HttpOnly", "Secure", "SameSite=Strict"} {
		if !strings.Contains(setCookie, want) {
			t.Fatalf("expected Set-Cookie to contain %q, got %q", want, setCookie)
		}
	}

	// 3. Invalid X-Forwarded-Prefix is ignored cleanly (data-base-path remains "")
	reqBad := httptest.NewRequest(http.MethodGet, "http://nh.example.com/", nil)
	reqBad.RemoteAddr = "127.0.0.1:41003"
	reqBad.Host = "nh.example.com"
	reqBad.Header.Set("X-Forwarded-Prefix", "/bad/../xss\"<script>")
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusOK || !strings.Contains(recBad.Body.String(), `data-base-path=""`) {
		t.Fatalf("expected invalid X-Forwarded-Prefix to be ignored, got %d", recBad.Code)
	}

	// 4. TrustProxy=false ignores X-Forwarded-Prefix even from loopback
	srvUntrusted := NewServer(Options{
		Listen:      "127.0.0.1:35567",
		TrustProxy:  false,
		RequireAuth: true,
		Token:       tok,
	})
	hUntrusted, err := srvUntrusted.buildHandler(srvUntrusted.savedCfg, tok)
	if err != nil {
		t.Fatalf("buildHandler untrusted: %v", err)
	}
	reqU := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/", nil)
	reqU.RemoteAddr = "127.0.0.1:41004"
	reqU.Host = "127.0.0.1:35567"
	reqU.Header.Set("X-Forwarded-Prefix", "/nh")
	recU := httptest.NewRecorder()
	hUntrusted.ServeHTTP(recU, reqU)
	if recU.Code != http.StatusOK || !strings.Contains(recU.Body.String(), `data-base-path=""`) {
		t.Fatalf("expected TrustProxy=false to ignore X-Forwarded-Prefix, got %d", recU.Code)
	}
}

func TestPhase5CookieSessionLoginLogoutRateLimitCSRFAndBounds(t *testing.T) {
	var coreSawCookie string
	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreSawCookie = r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer mockCore.Close()

	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	defer cli.Close()

	tok := "phase5-cookie-token-0123456789ab"
	cfgPath := filepath.Join(t.TempDir(), "webui.json")
	srv := NewServer(Options{
		Listen:      "127.0.0.1:35567",
		BasePath:    "/nh",
		RequireAuth: true,
		Token:       tok,
		ConfigPath:  cfgPath,
		Client:      cli,
	})
	h, err := srv.buildHandler(srv.savedCfg, tok)
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}

	// 1. POST /nh/webui/login without X-NH-Control is rejected (CSRF protection)
	reqNoHdr := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:35567/nh/webui/login", strings.NewReader(`{"token":"`+tok+`"}`))
	reqNoHdr.Host = "127.0.0.1:35567"
	recNoHdr := httptest.NewRecorder()
	h.ServeHTTP(recNoHdr, reqNoHdr)
	if recNoHdr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 MISSING_HEADER without X-NH-Control, got %d", recNoHdr.Code)
	}

	// 2. Valid POST /nh/webui/login issues HttpOnly SameSite=Strict cookie scoped to Path=/nh
	reqLogin := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:35567/nh/webui/login", strings.NewReader(`{"token":"`+tok+`"}`))
	reqLogin.Host = "127.0.0.1:35567"
	reqLogin.Header.Set("Origin", "http://127.0.0.1:35567")
	reqLogin.Header.Set("Sec-Fetch-Site", "same-origin")
	reqLogin.Header.Set("X-NH-Control", "1")
	recLogin := httptest.NewRecorder()
	h.ServeHTTP(recLogin, reqLogin)
	if recLogin.Code != http.StatusOK || !strings.Contains(recLogin.Body.String(), `"authenticated":true`) {
		t.Fatalf("expected 200 login, got %d: %s", recLogin.Code, recLogin.Body.String())
	}
	cookies := recLogin.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookieName || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Path != "/nh" {
		t.Fatalf("unexpected login cookie: %+v", cookies)
	}
	sessCookie := cookies[0]

	// 3. Cookie authorizes GET /nh/webui/config, GET /nh/api/v1/snapshot (never leaks Cookie to Core), and POST /nh/webui/sse-ticket
	reqCfg := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/nh/webui/config", nil)
	reqCfg.Host = "127.0.0.1:35567"
	reqCfg.AddCookie(sessCookie)
	recCfg := httptest.NewRecorder()
	h.ServeHTTP(recCfg, reqCfg)
	var pub PublicConfig
	if recCfg.Code != http.StatusOK || json.NewDecoder(recCfg.Body).Decode(&pub) != nil || !pub.Authenticated || pub.BasePath != "/nh" {
		t.Fatalf("expected cookie-authenticated PublicConfig, got %d pub=%+v", recCfg.Code, pub)
	}

	reqSnap := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/nh/api/v1/snapshot", nil)
	reqSnap.Host = "127.0.0.1:35567"
	reqSnap.AddCookie(sessCookie)
	recSnap := httptest.NewRecorder()
	h.ServeHTTP(recSnap, reqSnap)
	if recSnap.Code != http.StatusOK || coreSawCookie != "" {
		t.Fatalf("expected cookie-authed snapshot 200 and stripped upstream Cookie, got %d cookie=%q", recSnap.Code, coreSawCookie)
	}

	reqTicket := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:35567/nh/webui/sse-ticket", strings.NewReader("{}"))
	reqTicket.Host = "127.0.0.1:35567"
	reqTicket.Header.Set("X-NH-Control", "1")
	reqTicket.AddCookie(sessCookie)
	recTicket := httptest.NewRecorder()
	h.ServeHTTP(recTicket, reqTicket)
	if recTicket.Code != http.StatusOK || !strings.Contains(recTicket.Body.String(), `"ticket"`) {
		t.Fatalf("expected cookie-authed SSE ticket 200, got %d: %s", recTicket.Code, recTicket.Body.String())
	}

	// 4. CSRF guards STILL enforced on cookie-authenticated requests (bad Origin, cross-site Sec-Fetch-Site, missing X-NH-Control)
	for _, tc := range []struct {
		name   string
		method string
		origin string
		sfs    string
		hdr    string
	}{
		{"bad-origin", http.MethodPost, "http://evil.example", "same-origin", "1"},
		{"cross-site", http.MethodPost, "http://127.0.0.1:35567", "cross-site", "1"},
		{"no-control-hdr", http.MethodPost, "http://127.0.0.1:35567", "same-origin", ""},
	} {
		r := httptest.NewRequest(tc.method, "http://127.0.0.1:35567/nh/api/v1/hosts/flush", strings.NewReader("{}"))
		r.Host = "127.0.0.1:35567"
		r.AddCookie(sessCookie)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if tc.sfs != "" {
			r.Header.Set("Sec-Fetch-Site", tc.sfs)
		}
		if tc.hdr != "" {
			r.Header.Set("X-NH-Control", tc.hdr)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("CSRF check %s expected 403, got %d: %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// 5. POST /nh/webui/logout deletes session and emits Max-Age=0 cookie; old cookie immediately rejected
	reqLogout := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:35567/nh/webui/logout", strings.NewReader("{}"))
	reqLogout.Host = "127.0.0.1:35567"
	reqLogout.Header.Set("X-NH-Control", "1")
	reqLogout.AddCookie(sessCookie)
	recLogout := httptest.NewRecorder()
	h.ServeHTTP(recLogout, reqLogout)
	if recLogout.Code != http.StatusOK || !strings.Contains(recLogout.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("expected logout 200 with Max-Age=0 cookie, got %d cookie=%q", recLogout.Code, recLogout.Header().Get("Set-Cookie"))
	}

	reqAfter := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:35567/nh/api/v1/snapshot", nil)
	reqAfter.Host = "127.0.0.1:35567"
	reqAfter.AddCookie(sessCookie)
	recAfter := httptest.NewRecorder()
	h.ServeHTTP(recAfter, reqAfter)
	if recAfter.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", recAfter.Code)
	}

	// 6. Rate limiting on POST /nh/webui/login blocks repeated wrong tokens (429)
	srv.authLimiter.reset()
	for i := 0; i < defaultAuthFailureLimit; i++ {
		bad := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:35567/nh/webui/login", strings.NewReader(`{"token":"wrong-token-attempt"}`))
		bad.Host = "127.0.0.1:35567"
		bad.Header.Set("X-NH-Control", "1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, bad)
		if i == defaultAuthFailureLimit-1 && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("expected 429 RATE_LIMITED on login failure #%d, got %d", i+1, rec.Code)
		}
	}

	// 7. Bounded session store evicts oldest when exceeding maxWebUISessions (64)
	srv.clearSessions()
	firstSID, err := srv.createSession()
	if err != nil {
		t.Fatalf("createSession #1: %v", err)
	}
	for i := 0; i < maxWebUISessions; i++ {
		if _, err := srv.createSession(); err != nil {
			t.Fatalf("createSession #%d: %v", i+2, err)
		}
	}
	srv.sessionMu.Lock()
	count := len(srv.sessions)
	_, stillHasFirst := srv.sessions[firstSID]
	srv.sessionMu.Unlock()
	if count != maxWebUISessions || stillHasFirst {
		t.Fatalf("expected bounded session store size=%d and oldest evicted, got count=%d hasFirst=%v", maxWebUISessions, count, stillHasFirst)
	}

	// 8. Unauthenticated PATCH cannot modify basePath (403 FORBIDDEN_UNAUTH_CHANGE)
	unauthSrv := NewServer(Options{
		Listen:      "127.0.0.1:35567",
		RequireAuth: false,
		ConfigPath:  filepath.Join(t.TempDir(), "webui.json"),
	})
	hUnauth, err := unauthSrv.buildHandler(unauthSrv.savedCfg, "")
	if err != nil {
		t.Fatalf("buildHandler unauth: %v", err)
	}
	reqPatch := httptest.NewRequest(http.MethodPatch, "http://127.0.0.1:35567/webui/config", bytes.NewBufferString(`{"basePath":"/nh"}`))
	reqPatch.Host = "127.0.0.1:35567"
	reqPatch.Header.Set("X-NH-Control", "1")
	recPatch := httptest.NewRecorder()
	hUnauth.ServeHTTP(recPatch, reqPatch)
	if recPatch.Code != http.StatusForbidden || !strings.Contains(recPatch.Body.String(), "FORBIDDEN_UNAUTH_CHANGE") {
		t.Fatalf("expected 403 FORBIDDEN_UNAUTH_CHANGE for unauth basePath patch, got %d: %s", recPatch.Code, recPatch.Body.String())
	}
}
