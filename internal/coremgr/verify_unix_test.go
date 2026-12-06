//go:build !windows

package coremgr

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyAndHardenServiceDataDirRejectsSymlinkAndNonRoot(t *testing.T) {
	tmp := t.TempDir()
	realDir := filepath.Join(tmp, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(tmp, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	if err := verifyAndHardenServiceDataDir(filepath.Join(linkDir, "core")); err == nil {
		t.Fatalf("expected symlinked service dataDir ancestor to be rejected")
	}
	if os.Geteuid() != 0 {
		if err := verifyAndHardenServiceDataDir(filepath.Join(realDir, "core")); err == nil {
			t.Fatalf("expected non-root service dataDir to be rejected")
		}
	}
}
