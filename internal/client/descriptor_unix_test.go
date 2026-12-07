//go:build !windows

package client

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnixReadSafeDescriptorOwnershipAndPermissions(t *testing.T) {
	base := t.TempDir()
	validJSON := []byte(`{"httpUrl":"http://127.0.0.1:35566","secret":"unit-test-secret-0123456789"}`)

	// 1. Owner-private dir (0700) and file (0600) is accepted.
	goodDir := filepath.Join(base, "good")
	if err := os.Mkdir(goodDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(goodDir, 0o700); err != nil {
		t.Fatal(err)
	}
	goodPath := filepath.Join(goodDir, "core-endpoint.json")
	if err := os.WriteFile(goodPath, validJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(goodPath, 0o600); err != nil {
		t.Fatal(err)
	}
	desc, ok := readSafeDescriptor(goodPath)
	if !ok || desc.HTTPURL != "http://127.0.0.1:35566" {
		t.Fatalf("expected owner-private descriptor to be accepted, got ok=%v desc=%+v", ok, desc)
	}

	// 2. Group-writable or world-writable file MUST be rejected.
	for _, perm := range []os.FileMode{0o660, 0o666, 0o602} {
		if err := os.Chmod(goodPath, perm); err != nil {
			t.Fatal(err)
		}
		if _, ok := readSafeDescriptor(goodPath); ok {
			t.Fatalf("expected descriptor with mode %04o to be rejected", perm)
		}
	}
	if err := os.Chmod(goodPath, 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Group-writable or world-writable parent directory MUST be rejected.
	for _, perm := range []os.FileMode{0o775, 0o777, 0o702} {
		if err := os.Chmod(goodDir, perm); err != nil {
			t.Fatal(err)
		}
		if _, ok := readSafeDescriptor(goodPath); ok {
			t.Fatalf("expected descriptor in parent dir mode %04o to be rejected", perm)
		}
	}
	if err := os.Chmod(goodDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// 4. Symlinked descriptor file MUST be rejected.
	symFile := filepath.Join(goodDir, "sym-endpoint.json")
	if err := os.Symlink(goodPath, symFile); err != nil {
		t.Fatal(err)
	}
	if _, ok := readSafeDescriptor(symFile); ok {
		t.Fatalf("expected symlinked core-endpoint.json to be rejected")
	}

	// 5. Symlinked parent directory MUST be rejected.
	symDir := filepath.Join(base, "symdir")
	if err := os.Symlink(goodDir, symDir); err != nil {
		t.Fatal(err)
	}
	if _, ok := readSafeDescriptor(filepath.Join(symDir, "core-endpoint.json")); ok {
		t.Fatalf("expected descriptor under symlinked parent dir to be rejected")
	}

	// 6. System service path detection and root-only enforcement.
	for _, p := range []string{
		"/var/lib/networkhelper-core/core-endpoint.json",
		"/Library/Application Support/NetworkHelper/core/core-endpoint.json",
	} {
		if !isSystemServiceDescriptorPath(p) {
			t.Errorf("expected %q to be classified as a system service descriptor path", p)
		}
	}
	if isSystemServiceDescriptorPath(goodPath) {
		t.Errorf("expected temp path %q NOT to be classified as a system service descriptor path", goodPath)
	}
	if os.Geteuid() != 0 {
		info, err := os.Lstat(goodPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := verifyUnixDescriptorStat(goodPath, info, false, true); err == nil {
			t.Fatalf("expected non-root file to be rejected when systemOnly=true")
		}
	}
}
