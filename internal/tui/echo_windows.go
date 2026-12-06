//go:build windows

package tui

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// disableTerminalEcho disables console echo when r is an interactive Windows console.
func disableTerminalEcho(r io.Reader) (func(), bool) {
	f, ok := r.(*os.File)
	if !ok || f == nil {
		return nil, false
	}
	h := windows.Handle(f.Fd())
	var origMode uint32
	if err := windows.GetConsoleMode(h, &origMode); err != nil {
		return nil, false
	}
	newMode := origMode &^ windows.ENABLE_ECHO_INPUT
	if err := windows.SetConsoleMode(h, newMode); err != nil {
		return nil, false
	}
	return func() {
		_ = windows.SetConsoleMode(h, origMode)
	}, true
}
