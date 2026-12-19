package localrpc

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// PeerPID is the process at the other end of a unix socket connection (LOCAL_PEERPID).
func PeerPID(c net.Conn) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, fmt.Errorf("not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid int
	var serr error
	if err := raw.Control(func(fd uintptr) { pid, serr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID) }); err != nil {
		return 0, err
	}
	return pid, serr
}

func terminalOutputPeerOwner(c net.Conn) bool {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return false
	}
	var cred *unix.Xucred
	var credErr error
	err = raw.Control(func(fd uintptr) { cred, credErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED) })
	return err == nil && credErr == nil && cred != nil && cred.Uid == uint32(os.Geteuid())
}

// SameUser: the process at the other end of a unix socket connection runs as this process's user.
func SameUser(c net.Conn) bool { return terminalOutputPeerOwner(c) }
