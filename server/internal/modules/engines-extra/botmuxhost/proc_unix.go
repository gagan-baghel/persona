//go:build !windows

package botmuxhost

import (
	"os/exec"
	"syscall"
	"time"
)

// configureCommandCancel starts the BotMux CLI in its own session so a cancellation can kill the whole process group
// the Node.js CLI and its children share, mirroring the node root's process-group handling without importing it.
func configureCommandCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
}
