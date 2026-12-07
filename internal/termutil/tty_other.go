//go:build !windows && !linux && !darwin && !freebsd && !openbsd && !netbsd

package termutil

import "os"

// IsTerminal conservatively returns false on unsupported platforms.
func IsTerminal(*os.File) bool {
	return false
}
