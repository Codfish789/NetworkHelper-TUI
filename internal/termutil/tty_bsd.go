//go:build darwin || freebsd || openbsd || netbsd

package termutil

import (
	"os"

	"golang.org/x/sys/unix"
)

// IsTerminal reports whether f refers to an interactive BSD/macOS TTY.
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA)
	return err == nil
}
