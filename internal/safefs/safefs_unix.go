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

// OpenAppendRegularNoFollow creates or opens a regular file for appending without following symlinks,
// hardlinks (Nlink > 1), or blocking on FIFOs/device nodes.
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
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		_ = f.Close()
		return nil, fmt.Errorf("unable to verify link count of %s", path)
	}
	if uint64(st.Nlink) > 1 {
		_ = f.Close()
		return nil, fmt.Errorf("refusing hardlinked file %s (links=%d)", path, uint64(st.Nlink))
	}
	if err := syscall.SetNonblock(int(f.Fd()), false); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("clear O_NONBLOCK on %s: %w", path, err)
	}
	return f, nil
}

// OpenAppendElevatedRegularNoFollow behaves like OpenAppendRegularNoFollow and additionally
// enforces root ownership and owner-only permissions (no group/other bits) on the open descriptor.
func OpenAppendElevatedRegularNoFollow(path string, perm os.FileMode) (*os.File, error) {
	f, err := OpenAppendRegularNoFollow(path, perm)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat elevated append file %s: %w", path, err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		_ = f.Close()
		return nil, fmt.Errorf("unable to verify owner of elevated append file %s", path)
	}
	if st.Uid != 0 {
		_ = f.Close()
		return nil, fmt.Errorf("refusing elevated append file %s not owned by root (uid=%d)", path, st.Uid)
	}
	if mode := info.Mode().Perm(); mode&0o077 != 0 {
		_ = f.Close()
		return nil, fmt.Errorf("refusing elevated append file %s with overly permissive mode %04o", path, mode)
	}
	return f, nil
}

func checkOpenPrivateFile(f *os.File, path string) error {
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat private file %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s must be a regular non-symlink file", path)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("unable to verify owner of private file %s", path)
	}
	euid := uint32(os.Geteuid())
	if st.Uid != 0 && st.Uid != euid {
		return fmt.Errorf("refusing private file %s owned by uid %d (expected root or current euid %d)", path, st.Uid, euid)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("refusing private file %s with overly permissive mode %04o (remove group/other permissions, e.g. chmod 0600)", path, perm)
	}
	return nil
}
