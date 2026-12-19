//go:build linux

package runtimerelay

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// rtxSetNewProcessGroup puts the plugin in its own process group so the whole
// supervised tree can be signalled together during forced reaping.
func rtxSetNewProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func rtxSignalTerm(p *os.Process) error {
	return p.Signal(syscall.SIGTERM)
}

// rtxKillGroup sends SIGKILL to every process in the plugin's process group.
// The child was started with Setpgid, so its pgid equals its PID.
func rtxKillGroup(p *os.Process) error {
	if p == nil {
		return nil
	}
	return syscall.Kill(-p.Pid, syscall.SIGKILL)
}

// rtxOrphanProcesses returns PIDs of still-living processes whose command line
// references the on-the-fly binary build directory. The scan is limited to
// /proc and never matches this test binary (which lives outside the build dir).
func rtxOrphanProcesses(buildDir string) []int {
	var pids []int
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return pids
	}
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil {
			continue // process exited between readdir and read
		}
		args := strings.ReplaceAll(string(cmdline), "\x00", " ")
		if strings.Contains(args, buildDir) {
			if pid, err := strconv.Atoi(e.Name()); err == nil {
				pids = append(pids, pid)
			}
		}
	}
	return pids
}

// rtxOpenFDsUnder returns the open file descriptors of this test process whose
// resolved target lies under dir. Regular files are caught via readlink; bound
// Unix sockets are additionally matched in /proc/net/unix so a leaked socket
// cannot hide behind a socket:[inode] link.
func rtxOpenFDsUnder(dir string) []string {
	var leaks []string
	fdDir := "/proc/self/fd"
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		return leaks
	}
	absDir, _ := filepath.Abs(dir)
	for _, e := range entries {
		target, err := os.Readlink(filepath.Join(fdDir, e.Name()))
		if err != nil {
			continue
		}
		if strings.HasPrefix(target, absDir+string(os.PathSeparator)) || target == absDir {
			leaks = append(leaks, "fd "+e.Name()+" -> "+target)
		}
	}
	if data, err := os.ReadFile("/proc/net/unix"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			// Path is the final column for a bound socket; it may carry " (deleted)".
			path := fields[len(fields)-1]
			path = strings.TrimSuffix(path, " (deleted)")
			if strings.HasPrefix(path, absDir+string(os.PathSeparator)) || path == absDir {
				leaks = append(leaks, "unix socket "+path)
			}
		}
	}
	return leaks
}
