//go:build !windows

package kb

import (
	"io/fs"
	"syscall"
)

// fileInode is info's inode (metaStamp): a file replaced through a rename has a new one.
func fileInode(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Ino)
	}
	return 0
}
