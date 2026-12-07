//go:build linux

package termutil

import (
	"os"

	"golang.org/x/sys/unix"
)

// IsTerminal reports whether f refers to an interactive Linux TTY.
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}
