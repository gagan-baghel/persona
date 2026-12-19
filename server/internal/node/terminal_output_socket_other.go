//go:build !linux && !darwin

package node

import (
	"net"
	"runtime"
)

// Windows checks the socket's DACL when binding and rejects restricted peer
// identities before dispatch. Other platforms lack a supported peer UID check.
func terminalOutputSocketPrivate(_ net.Conn, binding *socketBinding) bool {
	return runtime.GOOS == "windows" && binding != nil && binding.matchesPath()
}
