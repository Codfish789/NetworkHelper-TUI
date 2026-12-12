//go:build windows

package updater

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func cleanupStaleOldExecutables(targetPath string) {
	dir := filepath.Dir(targetPath)
	baseLower := strings.ToLower(filepath.Base(targetPath))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	prefix := baseLower + "."
	legacy := baseLower + ".old"
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		nameLower := strings.ToLower(entry.Name())
		if nameLower == legacy || (strings.HasPrefix(nameLower, prefix) && strings.HasSuffix(nameLower, ".old")) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

// replaceExecutable atomically swaps a running Windows executable by moving the active binary
// aside to a randomized "<target>.<randHex>.old" path before renaming the verified replacement
// into place, and opportunistically removes stale "*.old" files from prior updates.
func replaceExecutable(tmpPath, targetPath string) error {
	cleanupStaleOldExecutables(targetPath)

	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return fmt.Errorf("generate backup executable suffix: %w", err)
	}
	oldPath := fmt.Sprintf("%s.%s.old", targetPath, hex.EncodeToString(rnd[:]))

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
