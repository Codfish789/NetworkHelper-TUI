package webui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPersistenceFailureKeepsConfigRetryable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webui.json")
	calls := 0
	s := NewServer(Options{Listen: DefaultListen, ConfigPath: path, OnPersistCoreChange: func(context.Context, bool) error {
		calls++
		if calls == 1 {
			return errors.New("start failed")
		}
		return nil
	}})
	if err := SaveConfig(path, s.Config()); err != nil {
		t.Fatal(err)
	}
	h, err := s.buildHandler(s.Config(), "")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{500, 200, 200} {
		r := httptest.NewRequest(http.MethodPatch, "http://"+DefaultListen+"/webui/config", strings.NewReader(`{"persistCore":true}`))
		r.Header.Set("X-NH-Control", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		disk, err := LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if w.Code != want || disk.PersistCore != (i > 0) || s.Config().PersistCore != disk.PersistCore || s.activeCfg.PersistCore != disk.PersistCore || calls != i+1 {
			t.Fatalf("attempt %d: HTTP %d, disk=%t, calls=%d, body=%s", i, w.Code, disk.PersistCore, calls, w.Body.String())
		}
	}
}

func TestCookieSessionsFollowActiveListener(t *testing.T) {
	const old = "static-test-token-1234567890"
	for _, tc := range []struct {
		name, token, patch string
		keep               bool
	}{
		{"ephemeral", "", "", true},
		{"unchanged", old, `{"token":"static-test-token-1234567890"}`, true},
		{"rotated", old, `{"token":"new-static-test-token-1234"}`, false},
		{"cleared", old, `{"clearToken":true}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewServer(Options{Listen: "127.0.0.1:0", BasePath: "/webui", Token: tc.token, RequireAuth: true, ConfigPath: filepath.Join(t.TempDir(), "webui.json")})
			if _, err := s.Start(); err != nil {
				t.Fatal(err)
			}
			defer s.Stop()
			var cookie *http.Cookie
			request := func(method, route, body string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, "http://"+DefaultListen+"/webui/webui/"+route, strings.NewReader(body))
				r.Header.Set("X-NH-Control", "1")
				if cookie != nil {
					r.AddCookie(cookie)
				}
				w := httptest.NewRecorder()
				s.httpSrv.Handler.ServeHTTP(w, r)
				if w.Code != 200 {
					t.Fatalf("%s: %d %s", route, w.Code, w.Body.String())
				}
				return w
			}
			login := request("POST", "login", `{"token":"`+s.sessionToken+`"}`)
			cookie = login.Result().Cookies()[0]
			if tc.patch != "" {
				request("PATCH", "config", tc.patch)
			}
			if !strings.Contains(request("GET", "config", "").Body.String(), `"authenticated":true`) {
				t.Fatal("staged change logged user out before restart")
			}
			if _, err := s.Restart(); err != nil {
				t.Fatal(err)
			}
			afterRestart := request("GET", "config", "")
			if cookies := afterRestart.Result().Cookies(); len(cookies) > 0 {
				t.Fatal("discovery response modified the login cookie")
			}
			if got := strings.Contains(afterRestart.Body.String(), `"authenticated":true`); got != tc.keep {
				t.Fatalf("after restart authenticated=%t, want %t", got, tc.keep)
			}
		})
	}
}

func TestForwardedPrefixRouteNameCollisions(t *testing.T) {
	const token = "static-test-token-1234567890"
	for _, prefix := range []string{"/webui", "/api", "/api/v1"} {
		s := NewServer(Options{Listen: DefaultListen, RequireAuth: true, Token: token, TrustProxy: true})
		h, err := s.buildHandler(s.Config(), token)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/webui/config", "/api/v1/snapshot", "/api/v1/rules/example.js", "/styles.css", "/backup.js", "/"} {
			for _, mount := range []string{"", prefix} {
				r := httptest.NewRequest("GET", "http://"+DefaultListen+mount+path, nil)
				r.RemoteAddr = "127.0.0.1:49712"
				r.Header.Set("X-Forwarded-Prefix", prefix)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				want := http.StatusOK
				if strings.HasPrefix(path, "/api/") {
					want = http.StatusUnauthorized
				}
				if w.Code != want {
					t.Errorf("prefix %s, path %s: HTTP %d, want %d", prefix, mount+path, w.Code, want)
				}
			}
		}
	}
}

func TestPersistenceSaveFailureRollsBackRuntime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webui.json")
	calls := []bool{}
	s := NewServer(Options{Listen: DefaultListen, ConfigPath: path, OnPersistCoreChange: func(_ context.Context, enabled bool) error {
		calls = append(calls, enabled)
		if enabled {
			return os.Mkdir(path, 0700)
		}
		return nil
	}})
	if err := s.SetCorePersistence(context.Background(), true); err == nil {
		t.Fatal("save to a directory should fail")
	}
	if len(calls) != 2 || !calls[0] || calls[1] || s.Config().PersistCore || s.activeCfg.PersistCore {
		t.Fatalf("failed save did not restore the runtime: %v", calls)
	}
}

func TestConfigChangesMergeConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webui.json")
	base := DefaultConfig()
	if err := SaveConfig(path, base); err != nil {
		t.Fatal(err)
	}
	listener, background := base, base
	listener.Listen = "127.0.0.1:39876"
	background.PersistCore = true
	done := make(chan error, 2)
	for _, edit := range []Config{listener, background} {
		go func() { _, err := SaveConfigChanges(path, base, edit); done <- err }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	disk, err := LoadConfig(path)
	if err != nil || disk.Listen != listener.Listen || !disk.PersistCore {
		t.Fatalf("lost update: cfg=%+v err=%v", disk, err)
	}
	stale := base
	stale.Listen = "127.0.0.1:39999"
	if _, err := SaveConfigChanges(path, base, stale); !errors.Is(err, errConfigConflict) {
		t.Fatalf("expected same-field conflict, got %v", err)
	}
}

func TestPersistenceWriteParticipatesInControllerTransition(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webui.json")
	calls := 0
	s := NewServer(Options{Listen: DefaultListen, ConfigPath: path, OnPersistCoreCommit: func(_ context.Context, enabled bool, commit func() error) error {
		calls++
		if !enabled {
			t.Fatal("unexpected toggle")
		}
		if calls == 1 {
			// The startup succeeded but a directory appeared in place of the file.
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
		}
		err := commit()
		if calls == 1 && err == nil {
			t.Fatal("controller did not see write failure")
		}
		return err
	}})
	for attempt := 1; attempt <= 2; attempt++ {
		if err := s.SetCorePersistence(context.Background(), true); err == nil || s.Config().PersistCore || s.activeCfg.PersistCore {
			t.Fatalf("attempt %d: expected uncommitted state: %v", attempt, err)
		}
	}
	if calls != 1 {
		t.Fatalf("known invalid destination should prevent startup, controller called %d times", calls)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCorePersistence(context.Background(), true); err != nil || !s.Config().PersistCore || !s.activeCfg.PersistCore || calls != 2 {
		t.Fatalf("retry failed: calls=%d err=%v", calls, err)
	}
}

func TestSavedListenerKeepsIndependentPersistenceAndWebUIChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webui.json")
	s := NewServer(Options{Listen: DefaultListen, ConfigPath: path})
	base := s.Config()
	if err := SaveConfig(path, base); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveCorePersistence(path, base, true); err != nil {
		t.Fatal(err)
	}
	edit := base
	edit.Listen = "127.0.0.1:38881"
	if err := s.ApplyConfig(edit); err != nil {
		t.Fatal(err)
	}
	fromWeb := s.Config()
	if !fromWeb.PersistCore {
		t.Fatal("listener reverted external CLI preference")
	}
	fromWeb.AutoCheckUpdates = new(bool)
	if err := s.ApplyConfig(fromWeb); err != nil {
		t.Fatal(err)
	}
	stale := base
	stale.BasePath = "/tui"
	if err := s.ApplyConfigChanges(base, stale); err != nil {
		t.Fatal(err)
	}
	disk, err := LoadConfig(path)
	if err != nil || !disk.PersistCore || disk.AutoCheckUpdatesEnabled() || disk.Listen != edit.Listen || disk.BasePath != "/tui" {
		t.Fatalf("lost concurrent changes: %+v err=%v", disk, err)
	}
	stale.Listen = "127.0.0.1:38882"
	if err := s.ApplyConfigChanges(base, stale); !errors.Is(err, errConfigConflict) {
		t.Fatalf("stale listener was not rejected: %v", err)
	}
}

func TestConflictPublishesCurrentDiskConfigBeforeRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webui.json")
	s := NewServer(Options{Listen: DefaultListen, ConfigPath: path})
	base := s.Config()
	cli, web := base, base
	cli.Listen = "127.0.0.1:39991"
	web.Listen = "127.0.0.1:39992"
	if err := SaveConfig(path, cli); err != nil {
		t.Fatal(err)
	}
	h, err := s.buildHandler(base, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{http.StatusConflict, http.StatusOK} {
		r := httptest.NewRequest(http.MethodPatch, "http://"+DefaultListen+"/webui/config", strings.NewReader(`{"listen":"127.0.0.1:39992"}`))
		r.Header.Set("X-NH-Control", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d, want %d: %s", w.Code, want, w.Body.String())
		}
		expected := cli.Listen
		if want == http.StatusOK {
			expected = web.Listen
		}
		disk, err := LoadConfig(path)
		if err != nil || disk.Listen != expected || s.Config().Listen != expected {
			t.Fatalf("expected saved listener %s, got memory=%s disk=%s err=%v", expected, s.Config().Listen, disk.Listen, err)
		}
	}
}
