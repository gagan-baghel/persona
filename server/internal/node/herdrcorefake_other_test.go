//go:build !windows

package node

import "net"

func listenHCTest(path string) (net.Listener, string, error) {
	ln, err := net.Listen("unix", path)
	return ln, path, err
}
