package client

import (
	"os"
	"path/filepath"
	"runtime"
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
