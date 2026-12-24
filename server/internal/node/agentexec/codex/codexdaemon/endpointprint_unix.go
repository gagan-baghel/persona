//go:build !windows

package codexdaemon

import (
	"os"
	"syscall"
)

// fileInode is the file's inode number (EndpointPrint).
func fileInode(st os.FileInfo) uint64 {
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint64(sys.Ino)
	}
	return 0
}
