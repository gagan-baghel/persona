//go:build linux || darwin

package sysmon

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

var osHealth = healthReader{disk: readDisk, procs: userProcesses, files: openFiles}

// readDisk is statfs of the disk that holds dir, as the metrics count a disk (diskUsage).
func readDisk(dir string) (diskReading, bool) {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real // the disk the link leads to; the mount point is found from the real path
	}
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil || st.Bsize <= 0 || st.Blocks == 0 {
		return diskReading{}, false
	}
	dev, ok := devOf(dir)
	if !ok {
		return diskReading{}, false
	}
	used, total := diskUsage(st.Blocks, st.Bfree, st.Bavail, uint64(st.Bsize))
	return diskReading{dev: dev, mount: mountOf(dir, dev, &st), used: used, total: total, readOnly: readOnlyFS(&st)}, true
}

func devOf(path string) (uint64, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true //nolint:unconvert // int32 on macOS, uint64 on Linux
}

// openFiles is how many files this process has open (its descriptors; listing them takes one) and its limit. Go
// raises the soft limit to the hard one at start, so this is near only when descriptors leak.
func openFiles() (limitReading, bool) {
	var rl unix.Rlimit
	if unix.Getrlimit(unix.RLIMIT_NOFILE, &rl) != nil || rl.Cur == unix.RLIM_INFINITY || rl.Cur >= math.MaxInt64 {
		return limitReading{}, false
	}
	dir := "/dev/fd"
	if runtime.GOOS == "linux" {
		dir = "/proc/self/fd"
	}
	fds, err := os.ReadDir(dir)
	if err != nil {
		return limitReading{}, false
	}
	return limitReading{used: int64(len(fds)), limit: int64(rl.Cur)}, true
}

// finiteLimit is a resource limit as a count, 0 for none (infinite, or past what a count can be).
func finiteLimit(rl unix.Rlimit) int64 {
	if rl.Cur == unix.RLIM_INFINITY || rl.Cur >= math.MaxInt64 {
		return 0
	}
	return int64(rl.Cur)
}
