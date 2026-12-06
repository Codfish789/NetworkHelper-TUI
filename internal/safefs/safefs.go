package safefs

import (
	"fmt"
	"io"
)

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
