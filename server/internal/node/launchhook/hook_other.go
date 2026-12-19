//go:build !unix

package launchhook

import (
	"os"
	"os/exec"
)

func trustedOwner(os.FileInfo) bool {
	return false
}

func setSysProcAttr(*exec.Cmd) {}

func killProcessGroup(int) {}
