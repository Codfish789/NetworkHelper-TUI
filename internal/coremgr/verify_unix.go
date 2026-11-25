//go:build !windows

package coremgr

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func resolveSystemBinaryCandidates(name string) []string {
	return []string{
		filepath.Join("/usr/sbin", name),
		filepath.Join("/sbin", name),
		filepath.Join("/usr/bin", name),
		filepath.Join("/bin", name),
	}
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
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("refusing to register group/world-writable core binary %s as a privileged service", abs)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("unable to verify ownership of core binary %s", abs)
	}
	if st.Uid != 0 {
		return fmt.Errorf("refusing to register core binary %s not owned by root (uid=%d)", abs, st.Uid)
	}

	cur := filepath.Dir(abs)
	for {
		pinfo, err := os.Lstat(cur)
		if err != nil {
			return fmt.Errorf("stat core binary ancestor dir %s: %w", cur, err)
		}
		if pinfo.Mode()&os.ModeSymlink != 0 || !pinfo.IsDir() {
			return fmt.Errorf("refusing symlink or non-directory ancestor %s for privileged service binary", cur)
		}
		if pinfo.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("refusing privileged service binary under group/world-writable directory %s", cur)
		}
		pst, ok := pinfo.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("unable to verify ownership of ancestor directory %s", cur)
		}
		if pst.Uid != 0 {
			return fmt.Errorf("refusing privileged service binary under non-root directory %s (uid=%d)", cur, pst.Uid)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return nil
}
