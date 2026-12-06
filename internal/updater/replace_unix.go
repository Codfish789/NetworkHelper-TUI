//go:build !windows

package updater

import (
	"fmt"
	"os"
	"path/filepath"
)

// replaceExecutable marks the verified temporary binary executable (0755) and atomically renames
// it over targetPath on POSIX filesystems.
func replaceExecutable(tmpPath, targetPath string) error {
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return fmt.Errorf("chmod verified executable %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return fmt.Errorf("atomic rename (%s -> %s): %w", tmpPath, targetPath, err)
	}
	if dirF, err := os.Open(filepath.Dir(targetPath)); err == nil {
		_ = dirF.Sync()
		_ = dirF.Close()
	}
	return nil
}
