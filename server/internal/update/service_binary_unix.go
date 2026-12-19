//go:build unix

package update

import (
	"os"
	"syscall"
)

// FileDevIno returns the Unix device and inode identifiers of fi when available.
func FileDevIno(fi os.FileInfo) (dev, ino uint64, ok bool) {
	if fi == nil {
		return 0, 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, 0, false
	}
	return uint64(st.Dev), uint64(st.Ino), true
}
