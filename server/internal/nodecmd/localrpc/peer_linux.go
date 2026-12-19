package localrpc

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// PeerPID is the process at the other end of a unix socket connection (SO_PEERCRED).
func PeerPID(c net.Conn) (int, error) {
	cred, err := peerUcred(c)
	if err != nil {
		return 0, err
	}
	return int(cred.Pid), nil
}

func terminalOutputPeerOwner(c net.Conn) bool {
	cred, err := peerUcred(c)
	return err == nil && cred.Uid == uint32(os.Geteuid())
}

// SameUser: the process at the other end of a unix socket connection runs as this process's user.
func SameUser(c net.Conn) bool { return terminalOutputPeerOwner(c) }

func peerUcred(c net.Conn) (*unix.Ucred, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return nil, fmt.Errorf("not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return nil, err
	}
	var cred *unix.Ucred
	var serr error
	if err := raw.Control(func(fd uintptr) { cred, serr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }); err != nil {
		return nil, err
	}
	if serr != nil {
		return nil, serr
	}
	return cred, nil
}
