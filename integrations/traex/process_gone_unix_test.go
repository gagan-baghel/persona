//go:build !windows

package traex_test

import "syscall"

// processGone reports whether a child process with pid no longer exists. On
// Unix a zero-signal kill returns ESRCH for a reaped/absent process.
func processGone(pid int) bool {
	if pid <= 0 {
		return true
	}
	return syscall.Kill(pid, 0) == syscall.ESRCH
}
