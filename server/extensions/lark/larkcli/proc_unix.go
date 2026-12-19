//go:build !windows

package larkcli

import (
	"errors"
	"os"
	"syscall"
	"time"
)

func groupAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }

// After the leader exits its descendants may still own the group and pipes.
// Never signal a group whose PID has been taken by a different live leader.
func (c Command) sameGroup(pid int, mark string) bool {
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return true
	}
	return mark != "" && c.startMark(pid) == mark
}

func (c Command) stopGroup(proc *os.Process, mark string) error {
	pid := proc.Pid
	if mark != "" && !c.sameGroup(pid, mark) {
		return os.ErrProcessDone
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	// A concurrent fork on macOS can miss the first signal and keep the
	// pipes open. Repeat briefly while this group is still ours.
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(250 * time.Millisecond)
	defer deadline.Stop()
	for {
		select {
		case <-deadline.C:
			return nil
		case <-tick.C:
			if !c.sameGroup(pid, mark) || syscall.Kill(-pid, syscall.SIGKILL) != nil {
				return nil
			}
		}
	}
}

func (c Command) cleanupAfterExit(proc *os.Process, mark string) {
	if c.sameGroup(proc.Pid, mark) {
		_ = syscall.Kill(-proc.Pid, syscall.SIGKILL)
	}
}
