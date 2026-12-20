//go:build !windows

package nodekit

import (
	"os"
	"syscall"
)

// OpenNoBlock opens path for reading without waiting on it or following a link: a FIFO, or a link put where a
// file was looked at a moment before, neither hangs nor leads elsewhere.
func OpenNoBlock(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}

// OpenNoBlockInRoot opens path beneath root with the same non-blocking, no-follow flags.
func OpenNoBlockInRoot(root *os.Root, path string) (*os.File, error) {
	return root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}
