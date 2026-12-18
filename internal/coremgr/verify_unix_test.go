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

	// 2. prepareElevatedDetachedDataDir rejects symlink ancestors and non-root paths.
	if _, err := prepareElevatedDetachedDataDir(filepath.Join(linkDir, "sub")); err == nil {
		t.Fatalf("expected prepareElevatedDetachedDataDir to reject symlinked path")
	}
	canonTmp, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if _, err := prepareElevatedDetachedDataDir(filepath.Join(canonTmp, "elev-sub", "core")); err == nil {
			t.Fatalf("expected prepareElevatedDetachedDataDir to reject non-root temp directory")
		}
	}

	// 3. createAndHardenUnixDir creates 0700 dirs exclusively (never ignoring os.ErrExist)
	//    and verifyAndHardenExistingUnixDir refuses symlinks and group/world-writable dirs.
	fdDir := filepath.Join(canonTmp, "fd-safe")
	if err := createAndHardenUnixDir(fdDir, false); err != nil {
		t.Fatalf("createAndHardenUnixDir on new dir failed: %v", err)
	}
	info, err := os.Lstat(fdDir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("expected 0700 directory %s, got info=%v err=%v", fdDir, info, err)
	}
	if err := createAndHardenUnixDir(fdDir, false); err == nil {
		t.Fatalf("expected createAndHardenUnixDir to fail when directory already exists")
	}
	symTarget := filepath.Join(canonTmp, "sym-dir")
	if err := os.Symlink(fdDir, symTarget); err != nil {
		t.Fatal(err)
	}
	if err := createAndHardenUnixDir(symTarget, false); err == nil {
		t.Fatalf("expected createAndHardenUnixDir to reject pre-existing symlink")
	}
	if err := verifyAndHardenExistingUnixDir(symTarget, false); err == nil {
		t.Fatalf("expected verifyAndHardenExistingUnixDir to reject symlink")
	}
	wideDir := filepath.Join(canonTmp, "wide-dir")
	if err := os.Mkdir(wideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(wideDir, 0o775); err != nil {
		t.Fatal(err)
	}
	if err := verifyAndHardenExistingUnixDir(wideDir, false); err == nil {
		t.Fatalf("expected verifyAndHardenExistingUnixDir to reject group-writable directory")
	}

	// 4. Elevated StartDetached rejects unsafe ControlIPC.
	origElev := isProcessElevatedFn
	defer func() { isProcessElevatedFn = origElev }()
	isProcessElevatedFn = func() bool { return true }
	for _, badIPC := range []string{"relative/core.sock", "/run/../tmp/core.sock", "/tmp/evil.sock"} {
		if _, err := StartDetached(LaunchOptions{ControlIPC: badIPC}); err == nil {
			t.Errorf("expected elevated StartDetached to reject ControlIPC %q", badIPC)
		}
	}

	// 5. DefaultSystemDataDir returns an absolute Unix system path.
	if got := DefaultSystemDataDir(); !filepath.IsAbs(got) {
		t.Fatalf("expected absolute DefaultSystemDataDir, got %q", got)
	}
}
