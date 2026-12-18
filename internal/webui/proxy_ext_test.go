package webui

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/updater"
)

func TestWebUILogsStreamTicketAndCoreUpdateCheck(t *testing.T) {
	coreSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/snapshot":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"info":{"version":"1.4.0"}}`)
		case "/api/v1/logs/stream":
			if r.URL.Query().Get("ticket") != "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "event: log.entry\ndata: {\"type\":\"log.entry\",\"payload\":{\"seq\":1,\"message\":\"hello\"}}\n\n")
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
		case "/api/v1/rules/reset-builtins":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"version":5}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer coreSrv.Close()

	tok := "webui-test-token-0123456789abcdef"
	cli := client.New(client.Config{HTTPURL: coreSrv.URL})
	defer cli.Close()
	srv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: true,
		Token:       tok,
		Client:      cli,
	})
	srv.updateCheckFn = func(context.Context) (updater.CheckResult, error) {
		return updater.CheckResult{CurrentVersion: "1.4.3", LatestVersion: "1.4.3", UpdateAvailable: false}, nil
	}
	srv.coreUpdateCheckFn = func(_ context.Context, cur string) (updater.CheckResult, error) {
		return updater.CheckResult{CurrentVersion: cur, LatestVersion: "1.5.0", UpdateAvailable: true}, nil
	}
	u, err := srv.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Stop()
	base := strings.TrimRight(u, "/")

	// 1. /webui/update/check includes Core update status.
	req, _ := http.NewRequest(http.MethodGet, base+"/webui/update/check", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var upd updateCheckResponse
	_ = json.NewDecoder(resp.Body).Decode(&upd)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || upd.Core == nil || !upd.Core.UpdateAvailable || upd.Core.CurrentVersion != "1.4.0" {
		t.Fatalf("unexpected update check response: status=%d body=%+v", resp.StatusCode, upd)
	}

	// 2. /api/v1/logs/stream rejects unauthenticated, accepts single-use SSE ticket, strips ticket upstream.
	unauthResp, err := http.Get(base + "/api/v1/logs/stream")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated /api/v1/logs/stream, got %d", unauthResp.StatusCode)
	}

	tReq, _ := http.NewRequest(http.MethodPost, base+"/webui/sse-ticket", strings.NewReader("{}"))
	tReq.Header.Set("Authorization", "Bearer "+tok)
	tReq.Header.Set("X-NH-Control", "1")
	tResp, err := http.DefaultClient.Do(tReq)
	if err != nil {
		t.Fatal(err)
	}
	var ticketBody struct {
		Ticket string `json:"ticket"`
	}
	_ = json.NewDecoder(tResp.Body).Decode(&ticketBody)
	_ = tResp.Body.Close()
	if ticketBody.Ticket == "" {
		t.Fatalf("expected non-empty SSE ticket")
	}

	sResp, err := http.Get(base + "/api/v1/logs/stream?ticket=" + ticketBody.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	defer sResp.Body.Close()
	if sResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on ticketed /api/v1/logs/stream, got %d", sResp.StatusCode)
	}
	line, _ := bufio.NewReader(sResp.Body).ReadString('\n')
	if !strings.Contains(line, "log.entry") {
		t.Fatalf("unexpected SSE first line: %q", line)
	}

	// 3. New POST endpoint forwards with CSRF/auth enforcement intact.
	rReq, _ := http.NewRequest(http.MethodPost, base+"/api/v1/rules/reset-builtins", strings.NewReader("{}"))
	rReq.Header.Set("Authorization", "Bearer "+tok)
	rReq.Header.Set("X-NH-Control", "1")
	rResp, err := http.DefaultClient.Do(rReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = rResp.Body.Close()
	if rResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for /api/v1/rules/reset-builtins, got %d", rResp.StatusCode)
	}
}
