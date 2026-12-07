//go:build !windows

package webui

import (
	"os"
	"testing"
)

func setTestFilePrivate(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("Chmod 0600 %s: %v", path, err)
	}
}

func setTestFileWorldReadable(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("Chmod 0644 %s: %v", path, err)
	}
}
