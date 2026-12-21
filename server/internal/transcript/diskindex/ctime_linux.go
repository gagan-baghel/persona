//go:build linux

package diskindex

import (
	"os"
	"syscall"
	"time"
)

// FileChangeTime is the file's status change time.
func FileChangeTime(info os.FileInfo) time.Time {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return time.Unix(st.Ctim.Sec, st.Ctim.Nsec)
	}
	return time.Time{}
}
