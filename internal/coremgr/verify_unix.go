//go:build !windows

package coremgr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func isProcessElevated() bool {
	return os.Geteuid() == 0
}

func defaultSystemDataDir() string {
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/NetworkHelper/core"
	}
	return "/var/lib/networkhelper-core"
}

func resolveSystemBinaryCandidates(name string) []string {
	return []string{
		filepath.Join("/usr/sbin", name),
		filepath.Join("/sbin", name),
		filepath.Join("/usr/bin", name),
		filepath.Join("/bin", name),
	}
}

func verifyUnixRootOwnedPath(path string, info os.FileInfo, expectDir bool) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink in privileged service path: %s", path)
	}
	if expectDir && !info.IsDir() {
		return fmt.Errorf("expected directory in privileged service path: %s", path)
	}
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("refusing group/world-writable privileged service path %s (mode %04o)", path, info.Mode().Perm())
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("unable to verify ownership of privileged service path %s", path)
	}
	if st.Uid != 0 {
		return fmt.Errorf("refusing privileged service path %s not owned by root (uid=%d)", path, st.Uid)
	}
	return nil
}

func unixTopDownChain(abs string) []string {
	var rev []string
	cur := filepath.Clean(abs)
	for {
		rev = append(rev, cur)
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	out := make([]string, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i]
	}
	return out
}

func verifyUnixDirFD(fd int, path string, requireRoot bool) error {
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return fmt.Errorf("fstat privileged service directory %s: %w", path, err)
	}
	if uint32(st.Mode)&syscall.S_IFMT != syscall.S_IFDIR {
		return fmt.Errorf("expected directory in privileged service path: %s", path)
	}
	if uint32(st.Mode)&0o022 != 0 {
		return fmt.Errorf("refusing group/world-writable privileged service directory %s (mode %04o)", path, uint32(st.Mode)&0o777)
	}
	if requireRoot && st.Uid != 0 {
		return fmt.Errorf("refusing privileged service directory %s not owned by root (uid=%d)", path, st.Uid)
	}
	return nil
}

// createAndHardenUnixDir creates a new directory exclusively (never ignoring os.ErrExist),
// opens it with O_RDONLY|O_DIRECTORY|O_NOFOLLOW, and hardens ownership/mode via Fchown/Fchmod.
func createAndHardenUnixDir(p string, requireRoot bool) error {
	if err := os.Mkdir(p, 0o700); err != nil {
		return fmt.Errorf("create service dataDir %s: %w", p, err)
	}
	fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return fmt.Errorf("open newly created service dataDir %s: %w", p, err)
	}
	defer syscall.Close(fd)

	if os.Geteuid() == 0 {
		if err := syscall.Fchown(fd, 0, 0); err != nil {
			return fmt.Errorf("fchown service dataDir %s to root: %w", p, err)
		}
	}
	if err := syscall.Fchmod(fd, 0o700); err != nil {
		return fmt.Errorf("fchmod service dataDir %s: %w", p, err)
	}
	return verifyUnixDirFD(fd, p, requireRoot)
}

func verifyAndHardenExistingUnixDir(p string, requireRoot bool) error {
	fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return fmt.Errorf("open service dataDir %s: %w", p, err)
	}
	defer syscall.Close(fd)

	if err := verifyUnixDirFD(fd, p, requireRoot); err != nil {
		return err
	}
	if err := syscall.Fchmod(fd, 0o700); err != nil {
		return fmt.Errorf("fchmod service dataDir %s: %w", p, err)
	}
	return verifyUnixDirFD(fd, p, requireRoot)
}

func verifyAndHardenUnixChildren(root string, depth int) error {
	if depth > 16 {
		return fmt.Errorf("service dataDir nesting exceeds safe depth limit at %s", root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return fmt.Errorf("enumerate service dataDir %s: %w", root, err)
	}
	for _, entry := range entries {
		child := filepath.Join(root, entry.Name())
		info, err := os.Lstat(child)
		if err != nil {
			return fmt.Errorf("stat %s: %w", child, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink inside privileged service dataDir: %s", child)
		}
		if err := verifyUnixRootOwnedPath(child, info, info.IsDir()); err != nil {
			return err
		}
		if info.IsDir() {
			if err := verifyAndHardenExistingUnixDir(child, true); err != nil {
				return err
			}
			if err := verifyAndHardenUnixChildren(child, depth+1); err != nil {
				return err
			}
		} else {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("refusing non-regular file inside privileged service dataDir: %s", child)
			}
			if st, ok := info.Sys().(*syscall.Stat_t); ok && uint64(st.Nlink) > 1 {
				return fmt.Errorf("refusing hardlinked file (links=%d) inside privileged service dataDir: %s", uint64(st.Nlink), child)
			}
		}
	}
	return nil
}

var forbiddenUnixServiceDataDirs = map[string]struct{}{
	"/":                            {},
	"/bin":                         {},
	"/boot":                        {},
	"/dev":                         {},
	"/etc":                         {},
	"/etc/systemd":                 {},
	"/etc/systemd/system":          {},
	"/home":                        {},
	"/lib":                         {},
	"/lib64":                       {},
	"/opt":                         {},
	"/proc":                        {},
	"/root":                        {},
	"/run":                         {},
	"/sbin":                        {},
	"/srv":                         {},
	"/sys":                         {},
	"/tmp":                         {},
	"/usr":                         {},
	"/usr/bin":                     {},
	"/usr/sbin":                    {},
	"/usr/lib":                     {},
	"/usr/lib64":                   {},
	"/usr/local":                   {},
	"/usr/local/bin":               {},
	"/usr/local/sbin":              {},
	"/var":                         {},
	"/var/lib":                     {},
	"/var/log":                     {},
	"/var/run":                     {},
	"/var/tmp":                     {},
	"/Applications":                {},
	"/Library":                     {},
	"/Library/Application Support": {},
	"/Library/LaunchDaemons":       {},
	"/Library/LaunchAgents":        {},
	"/System":                      {},
	"/Users":                       {},
	"/Volumes":                     {},
	"/private":                     {},
	"/private/etc":                 {},
	"/private/var":                 {},
	"/private/var/run":             {},
	"/private/tmp":                 {},
}

func validateUnixServiceDataDirPath(abs string) error {
	clean := filepath.Clean(abs)
	if clean == "" || !filepath.IsAbs(clean) {
		return fmt.Errorf("refusing non-absolute service dataDir: %s", abs)
	}
	if _, bad := forbiddenUnixServiceDataDirs[clean]; bad {
		return fmt.Errorf("refusing filesystem root or critical shared OS directory as service dataDir: %s (use a dedicated subdirectory)", clean)
	}
	for _, prefix := range []string{
		"/proc",
		"/sys",
		"/dev",
		"/usr/bin",
		"/usr/sbin",
		"/usr/lib",
		"/usr/lib64",
		"/etc/systemd",
		"/Library/LaunchDaemons",
	} {
		if strings.HasPrefix(clean, prefix+"/") {
			return fmt.Errorf("refusing protected/virtual OS path as service dataDir: %s", clean)
		}
	}
	// Reject bare user/temp shared roots themselves.
	if td := filepath.Clean(os.TempDir()); td != "" && td != "." && clean == td {
		return fmt.Errorf("refusing shared temporary directory root as service dataDir: %s (use a dedicated subdirectory)", clean)
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" && clean == filepath.Clean(home) {
		return fmt.Errorf("refusing user home root directory as service dataDir: %s (use a dedicated subdirectory)", clean)
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" && clean == filepath.Clean(cfgDir) {
		return fmt.Errorf("refusing user config root directory as service dataDir: %s (use a dedicated subdirectory)", clean)
	}
	return nil
}

func validateServiceControlIPC(ipc string) error {
	trimmed := strings.TrimSpace(ipc)
	if trimmed == "" {
		return nil
	}
	if err := ValidateServiceArg("controlIPC", trimmed); err != nil {
		return err
	}
	if !strings.HasPrefix(trimmed, "/") {
		return fmt.Errorf("refusing non-absolute Unix service controlIPC: %s", ipc)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return fmt.Errorf("refusing traversal segment in Unix service controlIPC: %s", ipc)
		}
	}
	clean := filepath.Clean(trimmed)
	if clean != trimmed || clean == "/" {
		return fmt.Errorf("refusing non-canonical Unix service controlIPC: %s", ipc)
	}
	if info, err := os.Lstat(clean); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink Unix service controlIPC: %s", clean)
		}
		if info.IsDir() {
			return fmt.Errorf("refusing directory as Unix service controlIPC: %s", clean)
		}
		if err := verifyUnixRootOwnedPath(clean, info, false); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat Unix service controlIPC %s: %w", clean, err)
	}
	for _, anc := range unixTopDownChain(filepath.Dir(clean)) {
		info, err := os.Lstat(anc)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				break
			}
			return fmt.Errorf("stat Unix service controlIPC ancestor %s: %w", anc, err)
		}
		if err := verifyUnixRootOwnedPath(anc, info, true); err != nil {
			return err
		}
	}
	return nil
}

func prepareElevatedDetachedDataDir(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("elevated dataDir cannot be empty")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve elevated dataDir %s: %w", dir, err)
	}
	abs = filepath.Clean(abs)
	if err := verifyAndHardenServiceDataDir(abs); err != nil {
		return "", err
	}
	return abs, nil
}

// verifyAndHardenServiceDataDir rejects symlinks and verifies root ownership + non-group/world-writable
// permissions along the entire ancestor chain BEFORE resolving paths, creates missing directories
// safely with 0700 root ownership, and verifies/hardens child entries inside dataDir.
func verifyAndHardenServiceDataDir(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return fmt.Errorf("service dataDir cannot be empty")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolve service dataDir %s: %w", dir, err)
	}
	abs = filepath.Clean(abs)
	if err := validateUnixServiceDataDirPath(abs); err != nil {
		return err
	}
	topDown := unixTopDownChain(abs)
	if len(topDown) == 0 {
		return fmt.Errorf("invalid service dataDir %s", dir)
	}

	// Step 1: Validate all existing ancestors BEFORE creating directories or resolving symlinks.
	firstMissing := len(topDown)
	for i, p := range topDown {
		info, lerr := os.Lstat(p)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				if firstMissing == len(topDown) {
					firstMissing = i
				}
				continue
			}
			return fmt.Errorf("stat service dataDir ancestor %s: %w", p, lerr)
		}
		if err := verifyUnixRootOwnedPath(p, info, true); err != nil {
			return err
		}
	}

	// Step 2: Create missing components top-down exclusively and harden via fd (O_DIRECTORY|O_NOFOLLOW).
	for i := firstMissing; i < len(topDown); i++ {
		if err := createAndHardenUnixDir(topDown[i], true); err != nil {
			return err
		}
	}

	// Step 3: Ensure leaf dataDir has strict 0700 permissions via fd and no unsafe children/symlinks
	// (prevents launchd/root log-file symlink attacks such as <dataDir>/core-service.log).
	if err := verifyAndHardenExistingUnixDir(abs, true); err != nil {
		return err
	}
	if err := verifyAndHardenUnixChildren(abs, 0); err != nil {
		return err
	}

	// Step 4: Confirm canonical path matches abs (proving no symlink traversal occurred).
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return fmt.Errorf("resolve canonical service dataDir %s: %w", abs, err)
	}
	if filepath.Clean(realPath) != abs {
		return fmt.Errorf("refusing symlink-redirected service dataDir %s -> %s", abs, realPath)
	}
	return nil
}

func verifyServiceBinarySafe(binPath string) error {
	abs, err := filepath.Abs(binPath)
	if err != nil {
		return fmt.Errorf("resolve core binary %s: %w", binPath, err)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return fmt.Errorf("stat core binary %s: %w", abs, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("core binary %s must be a regular non-symlink file", abs)
	}
	if err := verifyUnixRootOwnedPath(abs, info, false); err != nil {
		return err
	}

	cur := filepath.Dir(abs)
	for {
		pinfo, err := os.Lstat(cur)
		if err != nil {
			return fmt.Errorf("stat core binary ancestor dir %s: %w", cur, err)
		}
		if err := verifyUnixRootOwnedPath(cur, pinfo, true); err != nil {
			return err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return nil
}
