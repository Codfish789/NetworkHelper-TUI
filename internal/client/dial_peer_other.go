//go:build !windows && !linux && !darwin

package client

import "net"

func getUnixServerPeerUID(_ *net.UnixConn) (int, bool, error) {
	return -1, false, nil
}
