//go:build linux

package herdr

import (
	"net"

	"golang.org/x/sys/unix"
)

// recordPeerPID records the server process PID reported by SO_PEERCRED for unix socket connections.
// On Linux the kernel translates cred.Pid into the caller's PID namespace, so when herdr runs in a
// container PID namespace while the caller runs in the host PID namespace, PeerPID is herdr's host PID.
func (c *Client) recordPeerPID(conn net.Conn) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return
	}
	var cred *unix.Ucred
	var serr error
	if err := raw.Control(func(fd uintptr) {
		cred, serr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil || serr != nil || cred == nil || cred.Pid <= 0 {
		c.peerPID.Store(0)
		return
	}
	c.peerPID.Store(int64(cred.Pid))
}
