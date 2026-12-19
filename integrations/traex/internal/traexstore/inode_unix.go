//go:build !windows

package traexstore

import (
	"os"
	"syscall"
)

// fileInode returns the OS inode of a file, or 0 when the platform does not
// expose it. It is used only to detect atomic file replacement.
func fileInode(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}
