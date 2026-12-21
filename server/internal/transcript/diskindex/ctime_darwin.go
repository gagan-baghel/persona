//go:build darwin

package diskindex

import (
	"os"
	"syscall"
	"time"
)

// FileChangeTime is the file's status change time.
func FileChangeTime(info os.FileInfo) time.Time {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return time.Unix(st.Ctimespec.Sec, st.Ctimespec.Nsec)
	}
	return time.Time{}
}
