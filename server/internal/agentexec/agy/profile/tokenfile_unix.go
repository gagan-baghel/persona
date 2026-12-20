//go:build !windows

package profile

import (
	"os"
	"syscall"
)

// readNoFollow opens a file without following a symlink at its name or waiting on a FIFO.
const readNoFollow = os.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOFOLLOW
