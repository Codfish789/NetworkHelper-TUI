//go:build !windows

package client

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestValidateUnixSocketPathOwnershipAndSafety(t *testing.T) {
	// Keep the socket path short so macOS sockaddr_un.sun_path (104-byte limit) never rejects bind().
	dir, err := os.MkdirTemp("/tmp", "nh-sock-*")
	if err != nil {
		dir = t.TempDir()
	} else {
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
	}
	sockPath := filepath.Join(dir, "core.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix socket: %v", err)
	}
	defer ln.Close()

	// Valid current-user-owned Unix domain socket passes.
	got, err := validateUnixSocketPath(sockPath)
	if err != nil || got != sockPath {
		t.Fatalf("expected own Unix socket %s to pass, got %q err=%v", sockPath, got, err)
	}

	// Post-connect peer UID verification accepts current-user listener.
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		c, aerr := ln.Accept()
		if aerr == nil && c != nil {
			_ = c.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := dialIPC(ctx, sockPath, false)
	if err != nil {
		t.Fatalf("expected dialIPC against own Unix socket to pass peer UID verification, got err=%v", err)
	}
	_ = conn.Close()
	<-acceptDone

	// Direct verification policy checks: root (0) and current euid allowed, other UID rejected when supported.
	if err := verifyUnixPeerUID(sockPath, 0, true, 1000); err != nil {
		t.Fatalf("expected root peer UID 0 to be accepted, got %v", err)
	}
	if err := verifyUnixPeerUID(sockPath, 1000, true, 1000); err != nil {
		t.Fatalf("expected matching euid 1000 to be accepted, got %v", err)
	}
	if err := verifyUnixPeerUID(sockPath, 1001, true, 1000); err == nil {
		t.Fatalf("expected untrusted peer UID 1001 to be rejected for euid 1000")
	}
	if err := verifyUnixPeerUID(sockPath, -1, false, 1000); err != nil {
		t.Fatalf("expected unsupported platform check to succeed gracefully, got %v", err)
	}
	if err := verifyUnixPeerUIDWithPolicy(sockPath, 0, true, 1000, true); err != nil {
		t.Fatalf("expected root peer UID 0 to be accepted when systemOnly=true, got %v", err)
	}
	if err := verifyUnixPeerUIDWithPolicy(sockPath, 1000, true, 1000, true); err == nil {
		t.Fatalf("expected non-root peer UID 1000 to be rejected when systemOnly=true")
	}

	// Symlink to socket must be rejected.
	linkPath := filepath.Join(dir, "link.sock")
	if err := os.Symlink(sockPath, linkPath); err != nil {
		t.Fatal(err)
	}
	if _, err := validateUnixSocketPath(linkPath); err == nil {
		t.Fatalf("expected symlink Unix socket %s to be rejected", linkPath)
	}

	// Regular file must be rejected.
	regPath := filepath.Join(dir, "not-a-sock")
	if err := os.WriteFile(regPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := validateUnixSocketPath(regPath); err == nil {
		t.Fatalf("expected regular file %s to be rejected", regPath)
	}

	// Traversal segment and relative path must be rejected.
	if _, err := validateUnixSocketPath(dir + "/../core.sock"); err == nil {
		t.Fatalf("expected traversal socket path to be rejected")
	}
	if _, err := validateUnixSocketPath("relative.sock"); err == nil {
		t.Fatalf("expected relative socket path to be rejected")
	}
}
