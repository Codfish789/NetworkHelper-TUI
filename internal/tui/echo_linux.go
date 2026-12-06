//go:build linux

package tui

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// disableTerminalEcho disables TTY echo when r is an interactive Linux terminal.
func disableTerminalEcho(r io.Reader) (func(), bool) {
	f, ok := r.(*os.File)
	if !ok || f == nil {
		return nil, false
	}
	fd := int(f.Fd())
	orig, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return nil, false
	}
	next := *orig
	next.Lflag &^= unix.ECHO
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &next); err != nil {
		return nil, false
	}
	return func() {
		_ = unix.IoctlSetTermios(fd, unix.TCSETS, orig)
	}, true
}
