package webui

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
)

func TestGenerateSelfSignedTLSAndServeHTTPS(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls-out")
	res, err := GenerateSelfSignedTLS(dir, []string{"127.0.0.1", "::1", "localhost", "192.168.50.10", "mybox.local"})
	if err != nil {
		t.Fatalf("GenerateSelfSignedTLS failed: %v", err)
	}
	if res.CertPath == "" || res.KeyPath == "" || res.FingerprintSHA256 == "" {
		t.Fatalf("incomplete result: %+v", res)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(res.KeyPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 permissions on private key, got %#o", info.Mode().Perm())
		}
	}

	rawCert, err := os.ReadFile(res.CertPath)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(rawCert)
	if blk == nil {
		t.Fatalf("failed to decode cert PEM")
	}
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		t.Fatalf("expected ECDSA P-256 certificate, got %T", cert.PublicKey)
	}
	if len(cert.IPAddresses) < 3 || len(cert.DNSNames) < 2 {
		t.Fatalf("expected IP and DNS SANs, got IPs=%v DNS=%v", cert.IPAddresses, cert.DNSNames)
	}

	// Verify Server.Start() accepts the generated cert & serves HTTPS cleanly.
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	defer coreMock.Close()
	cli := client.New(client.Config{HTTPURL: coreMock.URL})
	defer cli.Close()

	srv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: true,
		TLSCertFile: res.CertPath,
		TLSKeyFile:  res.KeyPath,
		Client:      cli,
	})
	launchURL, err := srv.Start()
	if err != nil {
		t.Fatalf("HTTPS Server.Start failed: %v", err)
	}
	defer srv.Stop()
	if !strings.HasPrefix(launchURL, "https://") {
		t.Fatalf("expected https:// launchURL, got %q", launchURL)
	}

	baseURL := strings.Split(launchURL, "#")[0]
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	resp, err := hc.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("HTTPS GET / failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK over HTTPS, got %d", resp.StatusCode)
	}
}

func TestWebUIRestartEndpointAuthAndModes(t *testing.T) {
	coreMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	defer coreMock.Close()
	cli := client.New(client.Config{HTTPURL: coreMock.URL})
	defer cli.Close()

	// 1. Unauthenticated WebUI MUST reject POST /webui/restart with 403 FORBIDDEN_UNAUTH_CHANGE.
	unauthSrv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: false,
		Client:      cli,
	})
	unauthURL, err := unauthSrv.Start()
	if err != nil {
		t.Fatalf("unauth Start: %v", err)
	}
	defer unauthSrv.Stop()
	unauthBase := strings.TrimRight(strings.Split(unauthURL, "#")[0], "/")

	req, _ := http.NewRequest(http.MethodPost, unauthBase+"/webui/restart", strings.NewReader("{}"))
	req.Header.Set("X-NH-Control", "1")
	req.Header.Set("Origin", unauthBase)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("unauth POST /webui/restart: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(bodyBytes), "FORBIDDEN_UNAUTH_CHANGE") {
		t.Fatalf("expected 403 FORBIDDEN_UNAUTH_CHANGE, got %d: %s", resp.StatusCode, string(bodyBytes))
	}

	// 2. Authenticated WebUI with OnRestart hook -> rejects bad token (401), accepts valid token (202 mode=hook).
	hookCalled := make(chan struct{}, 1)
	hookSrv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: true,
		Token:       "webui-test-token-0123456789abcdef",
		Client:      cli,
		OnRestart: func(ctx context.Context) error {
			select {
			case hookCalled <- struct{}{}:
			default:
			}
			return nil
		},
	})
	hookSrv.restartDelay = 10 * time.Millisecond
	hookLaunch, err := hookSrv.Start()
	if err != nil {
		t.Fatalf("hook Start: %v", err)
	}
	defer hookSrv.Stop()
	hookBase := strings.TrimRight(strings.Split(hookLaunch, "#")[0], "/")

	badReq, _ := http.NewRequest(http.MethodPost, hookBase+"/webui/restart", strings.NewReader("{}"))
	badReq.Header.Set("X-NH-Control", "1")
	badReq.Header.Set("Origin", hookBase)
	badReq.Header.Set("Authorization", "Bearer wrong-token-0000000000")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong token, got %d", badResp.StatusCode)
	}

	okReq, _ := http.NewRequest(http.MethodPost, hookBase+"/webui/restart", strings.NewReader("{}"))
	okReq.Header.Set("X-NH-Control", "1")
	okReq.Header.Set("Origin", hookBase)
	okReq.Header.Set("Authorization", "Bearer webui-test-token-0123456789abcdef")
	okResp, err := http.DefaultClient.Do(okReq)
	if err != nil {
		t.Fatal(err)
	}
	var hookBody map[string]any
	_ = json.NewDecoder(okResp.Body).Decode(&hookBody)
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusAccepted || hookBody["mode"] != "hook" {
		t.Fatalf("expected 202 mode=hook, got %d %#v", okResp.StatusCode, hookBody)
	}
	select {
	case <-hookCalled:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected OnRestart hook to fire asynchronously")
	}

	// 3. Authenticated WebUI with mocked running OS service -> 202 mode=service.
	var svcRestarted atomic.Bool
	svcSrv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: true,
		Token:       "webui-svc-token-0123456789abcdef",
		Client:      cli,
	})
	svcSrv.restartDelay = 10 * time.Millisecond
	svcSrv.webuiStatusServiceFn = func(ctx context.Context) coremgr.ServiceStatus {
		return coremgr.ServiceStatus{Installed: true, Running: true}
	}
	svcSrv.webuiRestartServiceFn = func(ctx context.Context) (coremgr.ServiceStatus, error) {
		svcRestarted.Store(true)
		return coremgr.ServiceStatus{Installed: true, Running: true}, nil
	}
	svcLaunch, err := svcSrv.Start()
	if err != nil {
		t.Fatalf("svc Start: %v", err)
	}
	defer svcSrv.Stop()
	svcBase := strings.TrimRight(strings.Split(svcLaunch, "#")[0], "/")

	svcReq, _ := http.NewRequest(http.MethodPost, svcBase+"/webui/restart", strings.NewReader("{}"))
	svcReq.Header.Set("X-NH-Control", "1")
	svcReq.Header.Set("Origin", svcBase)
	svcReq.Header.Set("Authorization", "Bearer webui-svc-token-0123456789abcdef")
	svcResp, err := http.DefaultClient.Do(svcReq)
	if err != nil {
		t.Fatal(err)
	}
	var svcBody map[string]any
	_ = json.NewDecoder(svcResp.Body).Decode(&svcBody)
	svcResp.Body.Close()
	if svcResp.StatusCode != http.StatusAccepted || svcBody["mode"] != "service" {
		t.Fatalf("expected 202 mode=service, got %d %#v", svcResp.StatusCode, svcBody)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !svcRestarted.Load() && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if !svcRestarted.Load() {
		t.Fatalf("expected webuiRestartServiceFn to be invoked")
	}

	// 4. In-process Restart() preserves ephemeral session token.
	inProcSrv := NewServer(Options{
		Listen:      "127.0.0.1:0",
		RequireAuth: true,
		Client:      cli,
	})
	inProcSrv.webuiStatusServiceFn = func(ctx context.Context) coremgr.ServiceStatus {
		return coremgr.ServiceStatus{Installed: false, Running: false}
	}
	if _, err := inProcSrv.Start(); err != nil {
		t.Fatalf("inProc Start: %v", err)
	}
	defer inProcSrv.Stop()
	tokBefore := inProcSrv.SessionToken()
	if tokBefore == "" {
		t.Fatalf("expected ephemeral session token before restart")
	}
	if _, err := inProcSrv.Restart(); err != nil {
		t.Fatalf("inProc Restart: %v", err)
	}
	if got := inProcSrv.SessionToken(); got != tokBefore {
		t.Fatalf("expected ephemeral session token preserved across Restart(), before=%q after=%q", tokBefore, got)
	}
}
