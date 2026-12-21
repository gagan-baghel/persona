//go:build windows

package traexhome

import (
	"os/exec"
	"syscall"
)

// ProcessAlive reports whether pid is still a running process.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	ev, err := syscall.WaitForSingleObject(h, 0)
	return err == nil && ev == syscall.WAIT_TIMEOUT
}

func lookPath(file string) (string, error) {
	return exec.LookPath(file)
}
