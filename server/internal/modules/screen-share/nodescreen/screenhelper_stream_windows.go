//go:build windows

package nodescreen

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// The helper runs in the signed-in user's session with no window of its own, as the node's other children do
// (node/desktop_exec_windows.go).
func streamHelperSysProcAttr(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	cmd.SysProcAttr.HideWindow = true
}
