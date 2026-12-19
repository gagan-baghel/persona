//go:build linux

package sysmon

import (
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// mountOf walks up from dir while the parent is on the same device: statfs on Linux does not name the mount point.
func mountOf(dir string, dev uint64, _ *unix.Statfs_t) string {
	d := filepath.Clean(dir)
	for d != "/" && d != "." {
		parent := filepath.Dir(d)
		if pd, ok := devOf(parent); !ok || pd != dev {
			return d
		}
		d = parent
	}
	return "/"
}

func readOnlyFS(st *unix.Statfs_t) bool { return st.Flags&unix.ST_RDONLY != 0 }

// userProcesses is the tighter of the two limits a Linux user's new process can hit: RLIMIT_NPROC, which counts the
// user's tasks (threads, each zombie one; root is exempt), and the pids controller of the node's cgroup or one above
// it (a systemd service's or the user slice's TasksMax, a container's pids limit).
func userProcesses() (limitReading, bool) {
	var user limitReading
	if uid := os.Getuid(); uid != 0 {
		var rl unix.Rlimit
		if unix.Getrlimit(unix.RLIMIT_NPROC, &rl) == nil {
			user.limit = finiteLimit(rl)
		}
		cg, cgOK := cgroupPids(cgroupRoot, readFile("/proc/self/cgroup"))
		if user.limit == 0 && !cgOK {
			return limitReading{}, false
		}
		tasks, err := userTasks("/proc", uint32(uid))
		if err != nil {
			return cg, cgOK
		}
		tasks.limit = user.limit
		return tighter(tasks, cg), true
	}
	return cgroupPids(cgroupRoot, readFile("/proc/self/cgroup"))
}

func readFile(name string) []byte {
	b, _ := os.ReadFile(name)
	return b
}

// userTasks counts uid's tasks under procDir (a /proc) as RLIMIT_NPROC counts them, and finds the parent holding the
// most ended processes it never reaped.
func userTasks(procDir string, uid uint32) (limitReading, error) {
	ents, err := os.ReadDir(procDir)
	if err != nil {
		return limitReading{}, err
	}
	var out limitReading
	names, zombies := map[int]string{}, map[int]int{}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		fi, err := os.Stat(filepath.Join(procDir, e.Name()))
		if err != nil {
			continue // ended while listed
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); !ok || st.Uid != uid {
			continue
		}
		comm, state, ppid, threads, ok := parseTaskStat(readFile(filepath.Join(procDir, e.Name(), "stat")))
		if !ok {
			continue
		}
		names[pid] = comm
		out.used += int64(max(threads, 1))
		if state == "Z" {
			zombies[ppid]++
		}
	}
	out.culprit, out.culpritCount = culpritOf(zombies, names)
	return out, nil
}

// parseTaskStat reads /proc/<pid>/stat: "pid (comm) state ppid … num_threads …" (num_threads is the 20th field);
// comm may hold spaces and parentheses, so it ends at the last ')'.
func parseTaskStat(b []byte) (comm, state string, ppid, threads int, ok bool) {
	s := string(b)
	open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || end < open {
		return "", "", 0, 0, false
	}
	f := strings.Fields(s[end+1:])
	if len(f) < 18 {
		return "", "", 0, 0, false
	}
	ppid, _ = strconv.Atoi(f[1])
	threads, _ = strconv.Atoi(f[17])
	return s[open+1 : end], f[0], ppid, threads, true
}

// cgroupPids is the pids controller's count against its limit for the cgroup self names (/proc/self/cgroup) and each
// one above it, the nearest to its limit: a limit on the user slice holds the service under it too. v2 ("0::/a/b")
// or v1 ("N:pids:/a/b" under root/pids). False when no cgroup on the way has a limit (the host's root has none).
func cgroupPids(root string, self []byte) (limitReading, bool) {
	rel, base := "", ""
	for _, line := range strings.Split(string(self), "\n") {
		f := strings.SplitN(line, ":", 3)
		if len(f) != 3 {
			continue
		}
		if f[0] == "0" && f[1] == "" && base == "" {
			rel, base = f[2], root
		}
		for _, c := range strings.Split(f[1], ",") {
			if c == "pids" {
				rel, base = f[2], filepath.Join(root, "pids")
			}
		}
	}
	if base == "" || !strings.HasPrefix(rel, "/") {
		return limitReading{}, false
	}
	var best limitReading
	found := false
	for d := path.Clean(rel); ; d = path.Dir(d) {
		dir := filepath.Join(base, d)
		limit, okLimit := cgroupCount(readFile(filepath.Join(dir, "pids.max")))
		used, okUsed := cgroupCount(readFile(filepath.Join(dir, "pids.current")))
		if okLimit && okUsed {
			best, found = tighter(best, limitReading{used: used, limit: limit}), true
		}
		if d == "/" {
			break
		}
	}
	return best, found
}

// cgroupCount is a pids file's number; "max" (no limit), empty or nonsense is false.
func cgroupCount(b []byte) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n, err == nil && n > 0
}
