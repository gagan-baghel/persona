//go:build darwin

package runtimerelay

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func rtxSetNewProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func rtxSignalTerm(p *os.Process) error {
	return p.Signal(syscall.SIGTERM)
}

func rtxKillGroup(p *os.Process) error {
	if p == nil {
		return nil
	}
	return syscall.Kill(-p.Pid, syscall.SIGKILL)
}

// rtxOrphanProcesses best-effort scans the process table via ps. The strict
// orphan assertion is enforced on Linux in CI; macOS is a developer convenience.
func rtxOrphanProcesses(buildDir string) []int {
	out, err := exec.Command("ps", "-axo", "pid=,command=").Output()
	if err != nil {
		return nil
	}
	var pids []int
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, buildDir) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if pid, err := strconv.Atoi(fields[0]); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// rtxOpenFDsUnder is best-effort on macOS; the authoritative fd check runs on
// Linux. lsof may be absent in minimal toolchains, in which case nothing is
// reported rather than failing the build.
func rtxOpenFDsUnder(dir string) []string {
	absDir, _ := filepath.Abs(dir)
	out, err := exec.Command("lsof", "-t", "+D", absDir).Output()
	if err != nil {
		return nil
	}
	var leaks []string
	for _, field := range strings.Fields(string(out)) {
		leaks = append(leaks, "lsof pid "+field)
	}
	return leaks
}
