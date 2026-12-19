//go:build linux || darwin

package backup

import "golang.org/x/sys/unix"

func usableBackupSpace(dir string, need int64) bool {
	var fs unix.Statfs_t
	return unix.Access(dir, unix.W_OK|unix.X_OK) == nil &&
		unix.Statfs(dir, &fs) == nil && fs.Bsize > 0 && uint64(fs.Bavail)*uint64(fs.Bsize) >= uint64(need)
}
