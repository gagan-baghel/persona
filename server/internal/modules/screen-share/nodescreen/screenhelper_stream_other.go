//go:build !windows

package nodescreen

import "os/exec"

func streamHelperSysProcAttr(*exec.Cmd) {}
