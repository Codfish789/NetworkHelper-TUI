//go:build !windows

package coremgr

import (
	"fmt"
	"os"
	"path/filepath"
)

func verifyServiceBinarySafe(binPath string) error {
	info, err := os.Lstat(binPath)
	if err != nil {
		return fmt.Errorf("stat core binary %s: %w", binPath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("core binary %s must be a regular non-symlink file", binPath)
	}
	if info.Mode().Perm()&0o002 != 0 {
		return fmt.Errorf("refusing to register world-writable core binary %s as a privileged service", binPath)
	}
	parent := filepath.Dir(binPath)
	pinfo, err := os.Lstat(parent)
	if err != nil {
		return fmt.Errorf("stat core binary parent dir %s: %w", parent, err)
	}
	if pinfo.Mode().Perm()&0o002 != 0 {
		return fmt.Errorf("refusing to register core binary in world-writable directory %s", parent)
	}
	return nil
}
