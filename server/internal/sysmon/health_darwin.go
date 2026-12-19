//go:build darwin

package sysmon

import (
	"os"

	"golang.org/x/sys/unix"
)

// mountOf is the mount point statfs names (a walk up would stop at a firmlink such as /Users).
func mountOf(_ string, _ uint64, st *unix.Statfs_t) string {
	return unix.ByteSliceToString(st.Mntonname[:])
}

func readOnlyFS(st *unix.Statfs_t) bool { return st.Flags&unix.MNT_RDONLY != 0 }

// szomb is P_stat of a process that ended and was not reaped (sys/proc.h SZOMB).
const szomb = 5

// userProcesses is the user's processes against the lower of kern.maxprocperuid and RLIMIT_NPROC (root is exempt
// from both), from one sysctl of the process table.
func userProcesses() (limitReading, bool) {
	uid := os.Getuid()
	if uid == 0 {
		return limitReading{}, false
	}
	var limit int64
	if v, err := unix.SysctlUint32("kern.maxprocperuid"); err == nil {
		limit = int64(v)
	}
	var rl unix.Rlimit
	if unix.Getrlimit(unix.RLIMIT_NPROC, &rl) == nil {
		if l := finiteLimit(rl); l > 0 && (limit == 0 || l < limit) {
			limit = l
		}
	}
	if limit == 0 {
		return limitReading{}, false
	}
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.uid", uid)
	if err != nil {
		return limitReading{}, false
	}
	names, zombies := map[int]string{}, map[int]int{}
	for _, p := range procs {
		names[int(p.Proc.P_pid)] = unix.ByteSliceToString(p.Proc.P_comm[:])
		if p.Proc.P_stat == szomb {
			zombies[int(p.Eproc.Ppid)]++
		}
	}
	out := limitReading{used: int64(len(procs)), limit: limit}
	out.culprit, out.culpritCount = culpritOf(zombies, names)
	return out, true
}
