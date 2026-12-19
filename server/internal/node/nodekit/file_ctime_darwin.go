//go:build darwin

package nodekit

import (
	"os"
	"syscall"
	"time"
)

// FileChangeTime returns the file's status change time (ctime) from Stat_t.
func FileChangeTime(info os.FileInfo) time.Time {
	if info == nil {
		return time.Time{}
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return time.Unix(st.Ctimespec.Unix())
	}
	return time.Time{}
}
