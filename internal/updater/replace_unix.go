//go:build !windows

package updater

import (
	"fmt"
	"os"
	"path/filepath"
)

func targetExecutableMode(targetPath string) os.FileMode {
	info, err := os.Stat(targetPath)
	if err != nil {
		return 0o755
	}
	return (info.Mode().Perm() & 0o755) | 0o100
}

// replaceExecutable preserves the existing target binary's file mode (masked to <= 0755 with
// owner execute guaranteed) and atomically renames the verified binary over targetPath on POSIX filesystems.
func replaceExecutable(tmpPath, targetPath string) error {
	mode := targetExecutableMode(targetPath)
	if err := os.Chmod(tmpPath, mode); err != nil {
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
