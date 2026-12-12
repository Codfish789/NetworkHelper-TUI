//go:build !windows

package client

import (
	"os"
	"testing"
)

func setClientTestPrivateDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("Chmod 0700 %s: %v", dir, err)
	}
}

func setClientTestPrivateFile(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("Chmod 0600 %s: %v", path, err)
	}
}
