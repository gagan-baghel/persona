//go:build linux

package procinfo

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Stat is the fields of /proc/<pid>/stat after the process name (which may hold spaces and parentheses, so it is found
// from the right): index 0 is field 3, the state.
func Stat(pid int) ([]string, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return nil, err
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return nil, fmt.Errorf("/proc/%d/stat: no name", pid)
	}
	return strings.Fields(s[i+1:]), nil
}

// Parent is pid's parent process (field 4 of /proc/<pid>/stat).
func Parent(pid int) (int, error) {
	f, err := Stat(pid)
	if err != nil {
		return 0, err
	}
	if len(f) < 2 {
		return 0, fmt.Errorf("/proc/%d/stat: short", pid)
	}
	return strconv.Atoi(f[1])
}

// StartMarkFromStat extracts the canonical Linux start mark from parsed
// /proc/<pid>/stat fields (as returned by Stat). Zombie and dead processes
// (state Z or X) return ("", true); short or malformed stat fields return
// ("", false).
func StartMarkFromStat(fields []string) (string, bool) {
	if len(fields) > 0 && (fields[0] == "Z" || fields[0] == "X") {
		return "", true
	}
	if len(fields) < 20 {
		return "", false
	}
	mark, ok := CanonicalStartMark("linux:" + fields[19]) // field 22
	if !ok {
		return "", false
	}
	return mark, true
}

// StartMark is when pid started as "linux:<starttime>" (clock ticks since boot, field 22 of /proc/<pid>/stat), the
// same number Claude Code writes as procStart in its sessions/<pid>.json. A reused pid has another one. "" when the
// process is gone, and also when it is a zombie (state Z or X: killed or exited, not reaped by its parent yet), whose
// stat still reads with the old start: it no longer runs, as on Windows once a process has exited.
func StartMark(pid int) string {
	f, err := Stat(pid)
	if err != nil {
		return ""
	}
	mark, _ := StartMarkFromStat(f)
	return mark
}
