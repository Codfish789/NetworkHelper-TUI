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

func validateUnixSocketPathWithPolicy(raw string, systemOnly bool) (string, error) {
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
	if systemOnly {
		if st.Uid != 0 {
			return "", fmt.Errorf("refusing system Unix socket %s not owned by root (uid %d)", p, st.Uid)
		}
		return p, nil
	}
	euid := uint32(os.Geteuid())
	if st.Uid != 0 && st.Uid != euid {
		return "", fmt.Errorf("refusing Unix socket %s owned by untrusted uid %d (expected root or current euid %d)", p, st.Uid, euid)
	}
	return p, nil
}

func validateUnixSocketPath(raw string) (string, error) {
	return validateUnixSocketPathWithPolicy(raw, false)
}

func verifyUnixPeerUID(path string, peerUID int, supported bool, currentEUID int) error {
	return verifyUnixPeerUIDWithPolicy(path, peerUID, supported, currentEUID, false)
}

func verifyUnixPeerUIDWithPolicy(path string, peerUID int, supported bool, currentEUID int, systemOnly bool) error {
	if !supported {
		return nil
	}
	if systemOnly {
		if peerUID != 0 {
			return fmt.Errorf("refusing system Unix socket %s owned by non-root peer uid %d", path, peerUID)
		}
		return nil
	}
	if peerUID != 0 && peerUID != currentEUID {
		return fmt.Errorf("refusing Unix socket %s owned by untrusted peer uid %d (expected root or current euid %d)", path, peerUID, currentEUID)
	}
	return nil
}

func dialIPC(ctx context.Context, path string, systemOnly bool) (net.Conn, error) {
	cleanPath, err := validateUnixSocketPathWithPolicy(path, systemOnly)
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
	if err := verifyUnixPeerUIDWithPolicy(cleanPath, peerUID, supported, os.Geteuid(), systemOnly); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}
