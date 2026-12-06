//go:build !windows

package client

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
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
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("unable to verify owner UID of Unix socket %s", p)
	}
	euid := uint32(os.Geteuid())
	if st.Uid != 0 && st.Uid != euid {
		return "", fmt.Errorf("refusing Unix socket %s owned by untrusted uid %d (expected root or current euid %d)", p, st.Uid, euid)
	}
	return p, nil
}

func verifyUnixPeerUID(path string, peerUID int, supported bool, currentEUID int) error {
	if !supported {
		return nil
	}
	if peerUID != 0 && peerUID != currentEUID {
		return fmt.Errorf("refusing Unix socket %s owned by untrusted peer uid %d (expected root or current euid %d)", path, peerUID, currentEUID)
	}
	return nil
}

func dialIPC(ctx context.Context, path string) (net.Conn, error) {
	cleanPath, err := validateUnixSocketPath(path)
	if err != nil {
		return nil, err
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", cleanPath)
	if err != nil {
		return nil, err
	}
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return nil, fmt.Errorf("unexpected IPC connection type %T", conn)
	}
	peerUID, supported, err := getUnixServerPeerUID(uc)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := verifyUnixPeerUID(cleanPath, peerUID, supported, os.Geteuid()); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}
