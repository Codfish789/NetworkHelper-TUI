//go:build windows

package coremgr

import (
	"fmt"
	"os"
)

func verifyServiceBinarySafe(binPath string) error {
	info, err := os.Lstat(binPath)
	if err != nil {
		return fmt.Errorf("stat core binary %s: %w", binPath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("core binary %s must be a regular non-symlink file", binPath)
	}
	return nil
}
