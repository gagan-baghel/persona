//go:build linux || darwin

package local

import "syscall"

func workspaceFreeBytes(path string) (int64, bool) {
	var stat syscall.Statfs_t
	if syscall.Statfs(path, &stat) != nil {
		return 0, false
	}
	return int64(stat.Bfree) * int64(stat.Bsize), true
}
