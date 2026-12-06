//go:build !windows

package safefs

import (
	"fmt"
	"os"
	"syscall"
)

// OpenRegularFileNoFollow opens an existing regular file read-only without following symlinks
// or blocking on FIFOs/device nodes.
func OpenRegularFileNoFollow(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%s must be a regular non-symlink file", path)
	}
	if err := syscall.SetNonblock(int(f.Fd()), false); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("clear O_NONBLOCK on %s: %w", path, err)
	}
	return f, nil
}

// OpenAppendRegularNoFollow creates or opens a regular file for appending without following symlinks
// or blocking on FIFOs/device nodes.
func OpenAppendRegularNoFollow(path string, perm os.FileMode) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, perm)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%s must be a regular non-symlink file", path)
	}
	if err := syscall.SetNonblock(int(f.Fd()), false); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("clear O_NONBLOCK on %s: %w", path, err)
	}
	return f, nil
}
