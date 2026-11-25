//go:build !windows

package client

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
)

func validateUnixSocketPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" || !strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("invalid Unix socket path %q (must be absolute)", raw)
	}
	if strings.ContainsAny(p, "\r\n\x00") {
		return "", fmt.Errorf("unsafe Unix socket path %q", raw)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("Unix socket path %q must not contain traversal segments", raw)
		}
	}
	info, err := os.Lstat(p)
	if err != nil {
		return "", fmt.Errorf("stat Unix socket %s: %w", p, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeSocket == 0 {
		return "", fmt.Errorf("path %s is not a non-symlink Unix domain socket", p)
	}
	return p, nil
}

func dialIPC(ctx context.Context, path string) (net.Conn, error) {
	cleanPath, err := validateUnixSocketPath(path)
	if err != nil {
		return nil, err
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", cleanPath)
}
