//go:build darwin || linux

package writeboundary

import (
	"io/fs"
	"syscall"
)

func singleFileLink(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}
