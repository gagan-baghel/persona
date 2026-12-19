//go:build !windows

package egress

import "syscall"

// errConnReset is the error a read gets when the peer reset the connection.
const errConnReset = syscall.ECONNRESET
