//go:build !windows

package client

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/Codfish789/NetworkHelper-TUI/internal/safefs"
)

func isElevatedWindows() bool {
	return false
}

func systemDescriptorCandidates() []string {
	if runtime.GOOS == "darwin" {
		return []string{
			`/Library/Application Support/NetworkHelper/core/core-endpoint.json`,
			`/Library/Application Support/networkhelper-core/core-endpoint.json`,
		}
	}
	return []string{`/var/lib/networkhelper-core/core-endpoint.json`}
}

func isSystemServiceDescriptorPath(absPath string) bool {
	clean := filepath.Clean(absPath)
	return strings.HasPrefix(clean, "/var/lib/") ||
		strings.HasPrefix(clean, "/Library/Application Support/")
}

func verifyUnixDescriptorStat(path string, info os.FileInfo, expectDir, systemOnly bool) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink in endpoint descriptor path: %s", path)
	}
	if expectDir {
		if !info.IsDir() {
			return fmt.Errorf("endpoint descriptor parent is not a directory: %s", path)
		}
	} else if !info.Mode().IsRegular() {
		return fmt.Errorf("endpoint descriptor must be a regular file: %s", path)
	}
	if perm := info.Mode().Perm(); perm&0o022 != 0 {
		return fmt.Errorf("refusing group/world-writable endpoint descriptor path %s (mode %04o)", path, perm)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("unable to verify owner UID of %s", path)
	}
	if systemOnly {
		if st.Uid != 0 {
			return fmt.Errorf("refusing system service endpoint descriptor %s not owned by root (uid=%d)", path, st.Uid)
		}
		return nil
	}
	euid := uint32(os.Geteuid())
	if st.Uid != 0 && st.Uid != euid {
		return fmt.Errorf("refusing endpoint descriptor %s owned by untrusted uid %d (expected root or euid %d)", path, st.Uid, euid)
	}
	return nil
}

func readVerifiedDescriptorBytes(path string, maxBytes int64) ([]byte, bool, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, false, err
	}
	absPath = filepath.Clean(absPath)
	systemOnly := isSystemServiceDescriptorPath(absPath)

	parentDir := filepath.Dir(absPath)
	parentInfo, err := os.Lstat(parentDir)
	if err != nil {
		return nil, systemOnly, err
	}
	if err := verifyUnixDescriptorStat(parentDir, parentInfo, true, systemOnly); err != nil {
		return nil, systemOnly, err
	}

	f, err := safefs.OpenRegularFileNoFollow(absPath)
	if err != nil {
		return nil, systemOnly, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, systemOnly, err
	}
	if err := verifyUnixDescriptorStat(absPath, info, false, systemOnly); err != nil {
		return nil, systemOnly, err
	}
	if info.Size() > maxBytes {
		return nil, systemOnly, fmt.Errorf("%s exceeds maximum size (%d bytes)", absPath, maxBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, systemOnly, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, systemOnly, fmt.Errorf("%s exceeds maximum size (%d bytes)", absPath, maxBytes)
	}
	return raw, systemOnly, nil
}
