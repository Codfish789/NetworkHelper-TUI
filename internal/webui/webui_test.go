package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
)

func TestWebUIAuthAndCoreProxy(t *testing.T) {
	// Mock NetworkHelper-Core backend requiring coreSecret.
	const coreSecret = "core-secret-xyz"
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+coreSecret {
			http.Error(w, "unauthorized core", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"version":"1.0.0","protocolVersion":"1.0"}`)
	}))
	defer coreMock.Close()

	cli := client.New(client.Config{HTTPURL: coreMock.URL, Secret: coreSecret})
	srv := NewServer(Options{Listen: "127.0.0.1:0", Client: cli})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("Start WebUI failed: %v", err)
	}
	defer srv.Stop()

	parts := strings.Split(launchURL, "#token=")
	if len(parts) != 2 || parts[1] == "" {
		t.Fatalf("expected #token= in launch URL, got %q", launchURL)
	}
	baseURL, tok := strings.TrimRight(parts[0], "/"), parts[1]

	// 1. Static SPA serves cleanly without auth.
	resp, err := http.Get(baseURL + "/")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("static index failed: resp=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	// 2. Unauthenticated /api/v1/info must return 401.
	resp2, err := http.Get(baseURL + "/api/v1/info")
	if err != nil || resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without session token, got %v err=%v", resp2, err)
	}
	_ = resp2.Body.Close()

	// 3. Authenticated WebUI request proxies cleanly to Core with Core's own secret injected!
	req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/info", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp3, err := http.DefaultClient.Do(req)
	if err != nil || resp3.StatusCode != http.StatusOK {
		t.Fatalf("authenticated proxy failed: status=%v err=%v", resp3, err)
	}
	body, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if !strings.Contains(string(body), `"protocolVersion":"1.0"`) {
		t.Fatalf("unexpected proxied response: %s", string(body))
	}
}
