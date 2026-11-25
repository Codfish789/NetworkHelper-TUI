package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestIsLoopbackURL(t *testing.T) {
	good := []string{
		"http://127.0.0.1:35566",
		"https://127.0.0.1:35566",
		"http://localhost:35566",
		"http://[::1]:35566",
	}
	for _, u := range good {
		if !IsLoopbackURL(u) {
			t.Errorf("expected loopback URL %q to be valid", u)
		}
	}
	bad := []string{
		"",
		"http://192.168.1.5:35566",
		"https://evil.example:35566",
		"ftp://127.0.0.1:21",
		"http://0.0.0.0:35566",
	}
	for _, u := range bad {
		if IsLoopbackURL(u) {
			t.Errorf("expected non-loopback/invalid URL %q to be rejected", u)
		}
	}
}

func TestDiscoverRejectsNonLoopbackAndAcceptsValidLoopback(t *testing.T) {
	dir := t.TempDir()
	epPath := filepath.Join(dir, "core-endpoint.json")

	// Malicious non-loopback descriptor must be rejected.
	if err := os.WriteFile(epPath, []byte(`{"httpUrl":"http://evil.example:35566","secret":"stolen"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := readSafeDescriptor(epPath); ok {
		t.Fatalf("expected non-loopback core-endpoint.json to be rejected")
	}

	// Valid loopback descriptor is accepted.
	ipc := "/tmp/nh-test.sock"
	if runtime.GOOS == "windows" {
		ipc = `\\.\pipe\nh-test-pipe`
	}
	if err := os.WriteFile(epPath, []byte(`{"httpUrl":"http://127.0.0.1:35566","ipcPath":"`+filepath.ToSlash(ipc)+`","secret":"abc"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// Write properly JSON-escaped Windows pipe path.
		if err := os.WriteFile(epPath, []byte(`{"httpUrl":"http://127.0.0.1:35566","ipcPath":"\\\\.\\pipe\\nh-test-pipe","secret":"abc"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	desc, ok := readSafeDescriptor(epPath)
	if !ok {
		t.Fatalf("expected valid loopback core-endpoint.json to be accepted")
	}
	if desc.HTTPURL != "http://127.0.0.1:35566" || desc.Secret != "abc" {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
}

func TestValidateDiscoveredEndpointHardening(t *testing.T) {
	bad := []EndpointDescriptor{
		{HTTPURL: "http://user:pass@127.0.0.1:35566"},
		{HTTPURL: "http://127.0.0.1:35566/api"},
		{HTTPURL: "http://127.0.0.1:35566?foo=1"},
		{HTTPURL: "http://127.0.0.1:35566", Secret: "bad\r\nX-Injected: 1"},
		{HTTPURL: "http://127.0.0.1:35566", Secret: "null\x00byte"},
	}
	if runtime.GOOS == "windows" {
		bad = append(bad,
			EndpointDescriptor{IPCPath: `\\.\pipe\`},
			EndpointDescriptor{IPCPath: `\\.\pipe\..\evil`},
		)
	} else {
		bad = append(bad,
			EndpointDescriptor{IPCPath: "relative/core.sock"},
			EndpointDescriptor{IPCPath: "/tmp/../evil.sock"},
		)
	}
	for _, d := range bad {
		if ValidateDiscoveredEndpoint(d) {
			t.Errorf("expected descriptor %+v to be rejected", d)
		}
	}
}

func TestClientRejects3xxEmptyBodyAndSupportsCARotate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/info":
			w.Header().Set("Location", "http://evil.example/")
			w.WriteHeader(http.StatusFound)
		case "/api/v1/snapshot":
			w.WriteHeader(http.StatusOK)
		case "/api/v1/ca/rotate":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"exists":true,"valid":true,"fingerprintSha256":"deadbeef"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()

	if _, err := cli.Info(context.Background()); err == nil {
		t.Fatalf("expected 302 redirect response to fail")
	}
	if _, err := cli.Snapshot(context.Background()); err == nil {
		t.Fatalf("expected empty 200 JSON response body to fail")
	}
	ca, err := cli.CARotate(context.Background(), true)
	if err != nil || !ca.Valid || ca.FingerprintSHA256 != "deadbeef" {
		t.Fatalf("CARotate failed: ca=%+v err=%v", ca, err)
	}
}

func TestClientStreamEventsFlushAndUnexpectedEOF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cursor") == "99" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		// Omit trailing blank line to verify flush-on-EOF + io.ErrUnexpectedEOF.
		_, _ = io.WriteString(w, "data: {\"seq\":7,\"type\":\"config.updated\"}\n")
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()

	if err := cli.StreamEvents(context.Background(), 99, func(EventEnvelope) error { return nil }); err == nil {
		t.Fatalf("expected non-event-stream Content-Type to fail")
	}

	var got []EventEnvelope
	err := cli.StreamEvents(context.Background(), 1, func(ev EventEnvelope) error {
		got = append(got, ev)
		return nil
	})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected io.ErrUnexpectedEOF on server close, got %v", err)
	}
	if len(got) != 1 || got[0].Seq != 7 {
		t.Fatalf("expected final event to be flushed at EOF, got %+v", got)
	}
}

func TestProviderConcurrentCurrentAndClose(t *testing.T) {
	dir := t.TempDir()
	prov := NewProvider(Config{DataDir: dir})
	prov.minCheckStep = 0

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if c := prov.Current(); c == nil {
					t.Errorf("expected non-nil client before Close()")
					return
				}
			}
		}()
	}
	wg.Wait()
	prov.Close()
	if c := prov.Current(); c != nil {
		t.Fatalf("expected nil client after Close(), got %v", c)
	}
}
