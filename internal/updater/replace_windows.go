//go:build windows

package updater

import (
	"errors"
	"fmt"
	"os"
)

// replaceExecutable atomically swaps a running Windows executable by renaming the active
// binary to "<target>.old" before moving the verified replacement into place.
func replaceExecutable(tmpPath, targetPath string) error {
	oldPath := targetPath + ".old"
	_ = os.Remove(oldPath)

	hadExisting := false
	if _, err := os.Stat(targetPath); err == nil {
		hadExisting = true
		if err := os.Rename(targetPath, oldPath); err != nil {
			return fmt.Errorf("move current executable aside (%s -> %s): %w", targetPath, oldPath, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat target executable %s: %w", targetPath, err)
	}

	if err := os.Rename(tmpPath, targetPath); err != nil {
		if hadExisting {
			_ = os.Rename(oldPath, targetPath)
		}
		return fmt.Errorf("install verified executable (%s -> %s): %w", tmpPath, targetPath, err)
	}

	// Best-effort cleanup of the previous binary; Windows keeps it locked until the current process exits.
	_ = os.Remove(oldPath)
	return nil
}
