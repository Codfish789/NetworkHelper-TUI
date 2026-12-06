//go:build !windows && !linux && !darwin && !freebsd && !openbsd && !netbsd

package tui

import "io"

func disableTerminalEcho(io.Reader) (func(), bool) {
	return nil, false
}
