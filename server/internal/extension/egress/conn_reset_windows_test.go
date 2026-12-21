package egress

import "syscall"

// errConnReset is the error a read gets when the peer reset the connection: Winsock's WSAECONNRESET (10054). On
// Windows syscall.ECONNRESET is one of Go's invented errnos, which no socket call returns, and Errno.Is does not take
// one for the other (#33279).
const errConnReset = syscall.WSAECONNRESET
