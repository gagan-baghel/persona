//go:build windows

package larkcli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

func groupAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

func (c Command) stopGroup(proc *os.Process, mark string) error {
	if mark == "" {
		return proc.Kill()
	}
	pid := proc.Pid
	if c.startMark(pid) != mark {
		return os.ErrProcessDone
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	taskkill := filepath.Join(os.Getenv("SystemRoot"), "System32", "taskkill.exe")
	err := exec.CommandContext(ctx, taskkill, "/F", "/T", "/PID", strconv.Itoa(pid)).Run()
	if err != nil && c.startMark(pid) != mark {
		return os.ErrProcessDone
	}
	return err
}

// taskkill by PID is unsafe after the leader has exited.
func (Command) cleanupAfterExit(*os.Process, string) {}
