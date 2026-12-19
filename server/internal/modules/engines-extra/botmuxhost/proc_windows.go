//go:build windows

package botmuxhost

import (
	"os/exec"
	"syscall"
	"time"
)

const createNoWindow = 0x08000000

// configureCommandCancel puts the BotMux CLI in its own process group without a console window and kills it on
// cancellation. Process-group tree kill is not available with the standard library on Windows, so the direct process
// is stopped; this path is only compiled for the Windows build.
func configureCommandCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | createNoWindow}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return cmd.Process.Kill()
	}
	cmd.WaitDelay = 2 * time.Second
}
