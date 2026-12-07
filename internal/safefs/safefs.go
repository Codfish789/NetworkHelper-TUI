package safefs

import (
	"fmt"
	"io"
	"os"
)

func readBoundedOpenRegularFile(f *os.File, path string, maxBytes int64) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", path)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum size (%d bytes)", path, maxBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum size (%d bytes)", path, maxBytes)
	}
	return raw, nil
}

// ReadBoundedRegularFile opens path without following symlinks/reparse points,
// verifies it is a regular file, and reads at most maxBytes bytes.
func ReadBoundedRegularFile(path string, maxBytes int64) ([]byte, error) {
	if maxBytes < 0 {
		return nil, fmt.Errorf("invalid maxBytes %d", maxBytes)
	}
	f, err := OpenRegularFileNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readBoundedOpenRegularFile(f, path, maxBytes)
}

// CheckPrivateFile verifies that path is a regular non-symlink file owned by a trusted principal
// (root/current user on Unix; SYSTEM/Administrators/current user on Windows) with owner-private
// permissions (no group/other access on Unix; no Users/Everyone/Authenticated Users ACEs on Windows).
func CheckPrivateFile(path string) error {
	f, err := OpenRegularFileNoFollow(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return checkOpenPrivateFile(f, path)
}

// ReadBoundedPrivateFile opens path without following symlinks/reparse points, verifies private
// ownership and permissions on the open handle (zero TOCTOU), and reads at most maxBytes bytes.
func ReadBoundedPrivateFile(path string, maxBytes int64) ([]byte, error) {
	if maxBytes < 0 {
		return nil, fmt.Errorf("invalid maxBytes %d", maxBytes)
	}
	f, err := OpenRegularFileNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := checkOpenPrivateFile(f, path); err != nil {
		return nil, err
	}
	return readBoundedOpenRegularFile(f, path, maxBytes)
}
