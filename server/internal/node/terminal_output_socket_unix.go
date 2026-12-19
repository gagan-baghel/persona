//go:build linux || darwin

package node

import (
	"net"
	"os"
	"syscall"
)

// The inherited listener may have outlived a change to node.sock's mode.
// Verify the path still names the socket that accepted this connection and authenticate the
// peer's UID, including for connections accepted before a mode was repaired.
func terminalOutputSocketPrivate(c net.Conn, binding *socketBinding) bool {
	if binding == nil {
		return false
	}
	path := binding.path
	addr, ok := c.LocalAddr().(*net.UnixAddr)
	if !ok || addr.Name != path || !peerSameUser(c) {
		return false
	}
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o600 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) {
		return false
	}
	return os.SameFile(binding.boundFileInfo, fi)
}
