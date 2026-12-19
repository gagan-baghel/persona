//go:build !windows

package traexhome

import (
	"os/exec"
	"syscall"
)

// ProcessAlive reports whether pid exists for this user. kill(pid, 0) is the
// same liveness probe the host node uses (osproc.AliveMine).
func ProcessAlive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}

func lookPath(file string) (string, error) {
	return exec.LookPath(file)
}
