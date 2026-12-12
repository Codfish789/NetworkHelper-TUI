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
		"/var/tmp",
		"/usr/bin",
		"/usr/bin/sub",
		"/usr/sbin",
		"/usr/sbin/sub",
		"/usr/lib",
		"/usr/lib/sub",
		"/usr/lib64",
		"/usr/lib64/sub",
		"/usr/local/bin",
		"/usr/local/sbin",
		"/etc/systemd",
		"/etc/systemd/system",
		"/etc/systemd/sub",
		"/Library/LaunchDaemons",
		"/Library/LaunchDaemons/sub",
		"/Library/LaunchAgents",
		"/Applications",
		"/Library",
		"/Library/Application Support",
		"/System",
		"/Users",
		"/Volumes",
		"/private",
		"/private/etc",
		"/private/var",
		"/private/var/run",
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

func TestHardeningUnixControlIPCAndElevatedDetachedDataDir(t *testing.T) {
	// 1. validateServiceControlIPC rejects relative, traversal, non-canonical, symlink, and world-writable ancestors.
	if err := validateServiceControlIPC(""); err != nil {
		t.Fatalf("empty controlIPC should be allowed, got: %v", err)
	}
	for _, bad := range []string{
		"relative/core.sock",
		"/run/../tmp/core.sock",
		"/run//core.sock",
		"/",
		"/tmp/networkhelper-core.sock",
		"/run/bad\nline.sock",
	} {
		if err := validateServiceControlIPC(bad); err == nil {
			t.Errorf("expected validateServiceControlIPC(%q) to fail", bad)
		}
	}

	tmp := t.TempDir()
	realDir := filepath.Join(tmp, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(tmp, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	if err := validateServiceControlIPC(filepath.Join(linkDir, "core.sock")); err == nil {
		t.Fatalf("expected symlinked ancestor in Unix controlIPC to be rejected")
	}

	// 2. prepareElevatedDetachedDataDir rejects symlink ancestors and creates 0700 directories.
	if _, err := prepareElevatedDetachedDataDir(filepath.Join(linkDir, "sub")); err == nil {
		t.Fatalf("expected prepareElevatedDetachedDataDir to reject symlinked path")
	}
	// Resolve temp dir symlinks (e.g. /var -> /private/var on macOS) before testing canonical creation.
	canonTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatal(err)
	}
	created, err := prepareElevatedDetachedDataDir(filepath.Join(canonTmp, "elev-sub", "core"))
	if err != nil {
		t.Fatalf("prepareElevatedDetachedDataDir on clean path failed: %v", err)
	}
	info, err := os.Stat(created)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("expected 0700 directory %s, got info=%v err=%v", created, info, err)
	}
}
