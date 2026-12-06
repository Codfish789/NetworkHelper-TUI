//go:build darwin || freebsd || openbsd || netbsd

package tui

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// disableTerminalEcho disables TTY echo when r is an interactive BSD/macOS terminal.
func disableTerminalEcho(r io.Reader) (func(), bool) {
	f, ok := r.(*os.File)
	if !ok || f == nil {
		return nil, false
	}
	fd := int(f.Fd())
	orig, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		return nil, false
	}
	next := *orig
	next.Lflag &^= unix.ECHO
	if err := unix.IoctlSetTermios(fd, unix.TIOCSETA, &next); err != nil {
		return nil, false
	}
	return func() {
		_ = unix.IoctlSetTermios(fd, unix.TIOCSETA, orig)
	}, true
}
