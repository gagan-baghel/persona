//go:build !linux && !darwin

package runtimerelay

import (
	"os"
	"os/exec"
)

// The seven-phase E2E is authored and gated on Linux. These stubs keep the
// test package compiling on other host platforms; the strict orphan/fd checks
// are Linux-only by design.

func rtxSetNewProcessGroup(cmd *exec.Cmd) {
	// No portable process-group setup on this platform; the plugin is still
	// stopped directly via os.Process.Kill.
}

func rtxSignalTerm(p *os.Process) error {
	if p == nil {
		return nil
	}
	return p.Kill()
}

func rtxKillGroup(p *os.Process) error {
	if p == nil {
		return nil
	}
	return p.Kill()
}

func rtxOrphanProcesses(buildDir string) []int {
	return nil
}

func rtxOpenFDsUnder(dir string) []string {
	return nil
}
