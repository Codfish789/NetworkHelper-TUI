//go:build !windows

package coremgr

import (
	"os"
	"path/filepath"
	"strings"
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

func TestValidateUnixServiceDataDirRejectsRootsAndSharedOSDirs(t *testing.T) {
	rejected := []string{
		"/",
		"/bin",
		"/boot",
		"/dev",
		"/dev/shm",
		"/etc",
		"/home",
		"/lib",
		"/lib64",
		"/opt",
		"/proc",
		"/proc/self",
		"/root",
		"/run",
		"/sbin",
		"/srv",
		"/sys",
		"/sys/fs",
		"/tmp",
		"/usr",
		"/usr/local",
		"/var",
		"/var/lib",
		"/var/log",
		"/var/run",
		"/Applications",
		"/Library",
		"/Library/Application Support",
		"/System",
		"/Users",
		"/Volumes",
		"/private",
		"/private/etc",
		"/private/var",
		"/private/tmp",
	}
	for _, bad := range rejected {
		if err := verifyAndHardenServiceDataDir(bad); err == nil {
			t.Errorf("expected verifyAndHardenServiceDataDir(%q) to reject root/shared OS dir", bad)
		} else if !strings.Contains(strings.ToLower(err.Error()), "refusing") {
			t.Errorf("expected explicit refusal error for %q, got: %v", bad, err)
		}
	}

	// Dedicated subdirectories pass path validation.
	for _, good := range []string{
		"/var/lib/networkhelper-core",
		"/Library/Application Support/NetworkHelper/core",
		"/opt/networkhelper/data",
	} {
		if err := validateUnixServiceDataDirPath(good); err != nil {
			t.Errorf("expected dedicated subdirectory %q to pass validateUnixServiceDataDirPath, got: %v", good, err)
		}
	}
}
