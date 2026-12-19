package sysmon

import (
	"slices"

	"github.com/nwverse/persona/server/internal/proto"
)

// Machine health (#20496, docs/server/machines.md "Health problems"): what keeps the computer from running Agents now,
// read like the rest of the package without starting a process: statfs on the disks that matter, the user's processes
// (Linux /proc and the cgroup's pids files, macOS sysctl) and the process's own open files against their limits. The
// caller decides how often (node/machine_health.go: at most every 30 seconds, inside the sample loop, and at an Agent
// start). The thresholds are here, as plain functions over readings, so tests need no full disk or fork bomb.

// HealthPath is a directory whose disk matters, and what of the computer's it holds (proto.DiskHolds…); DirHolding
// makes one. The zero HealthPath names no directory and is skipped.
type HealthPath struct {
	dir   string
	holds string
}

// DirHolding is dir, whose disk holds what holds names (proto.DiskHolds…).
func DirHolding(dir, holds string) HealthPath { return HealthPath{dir: dir, holds: holds} }

// String is "holds dir", for logs and tests.
func (p HealthPath) String() string { return p.holds + " " + p.dir }

const (
	// diskLowBytes: a disk with less free (or less than a tenth of a small disk) is low; Agents' builds and installs
	// fill a couple of gigabytes quickly.
	diskLowBytes = 2 << 30
	// diskFullBytes: with less free (or less than 1/40 of a small disk) an Agent's first writes fail; starts are refused.
	diskFullBytes = 512 << 20
	// culpritMin: ended processes one parent never reaped worth naming it for.
	culpritMin = 50
)

// diskReading is a disk's numbers: used and total like df (total = used + what an ordinary user may still write).
type diskReading struct {
	dev         uint64 // the device, so two paths on one disk make one problem
	mount       string
	used, total int64
	readOnly    bool // nothing is written there: an immutable root or a mounted image, never full in a way that matters
}

// limitReading is a count against its limit (0: no limit known), and the parent holding the most unreaped children.
type limitReading struct {
	used, limit  int64
	culprit      string
	culpritCount int
}

// healthReader reads the system; a nil reader reads nothing (Windows, other systems). Tests fake them.
type healthReader struct {
	disk  func(dir string) (diskReading, bool)
	procs func() (limitReading, bool)
	files func() (limitReading, bool)
}

// Health is what keeps the computer from running Agents now: each disk of paths that is low (once, with everything of
// paths it holds), the user's processes and this process's open files near their limits. Empty when nothing does.
func Health(paths []HealthPath) []proto.MachineProblem { return osHealth.read(paths) }

// HealthDisks is Health and, from the same read, the free space of each writable disk of paths (once, with everything
// of paths it holds): what the hub's free-disk line reads. A read-only disk, or one whose size cannot be read, is not
// listed, as it is never a problem.
func HealthDisks(paths []HealthPath) ([]proto.MachineProblem, []proto.DiskSpace) {
	return osHealth.readDisks(paths)
}

// DiskProblem is the problem of the disk that holds dir, false when it has room (or cannot be read).
func DiskProblem(dir string, holds string) (proto.MachineProblem, bool) {
	if osHealth.disk == nil || dir == "" {
		return proto.MachineProblem{}, false
	}
	d, ok := osHealth.disk(dir)
	if !ok {
		return proto.MachineProblem{}, false
	}
	return diskProblem(d, []string{holds})
}

func (r healthReader) read(paths []HealthPath) []proto.MachineProblem {
	out, _ := r.readDisks(paths)
	return out
}

func (r healthReader) readDisks(paths []HealthPath) ([]proto.MachineProblem, []proto.DiskSpace) {
	var out []proto.MachineProblem
	var space []proto.DiskSpace
	if r.disk != nil {
		var disks []diskReading
		var holds [][]string
		for _, p := range paths {
			if p.dir == "" {
				continue
			}
			d, ok := r.disk(p.dir)
			if !ok {
				continue
			}
			i := slices.IndexFunc(disks, func(o diskReading) bool { return o.dev == d.dev })
			if i < 0 {
				disks, holds = append(disks, d), append(holds, nil)
				i = len(disks) - 1
			}
			if p.holds != "" && !slices.Contains(holds[i], p.holds) {
				holds[i] = append(holds[i], p.holds)
			}
		}
		for i, d := range disks {
			if p, ok := diskProblem(d, holds[i]); ok {
				out = append(out, p)
			}
			if !d.readOnly && d.total > 0 {
				space = append(space, proto.DiskSpace{Mount: d.mount, Holds: slices.Clone(holds[i]),
					Free: max(d.total-d.used, 0), Total: d.total})
			}
		}
	}
	if r.procs != nil {
		if c, ok := r.procs(); ok {
			if p, ok := countProblem(proto.ProblemProcesses, c); ok {
				out = append(out, p)
			}
		}
	}
	if r.files != nil {
		if c, ok := r.files(); ok {
			if p, ok := countProblem(proto.ProblemOpenFiles, c); ok {
				out = append(out, p)
			}
		}
	}
	return out, space
}

// diskProblem: under 2 GiB free (a tenth of a disk smaller than 20 GiB) a disk is low, under 512 MiB (1/40) full.
func diskProblem(d diskReading, holds []string) (proto.MachineProblem, bool) {
	if d.readOnly || d.total <= 0 {
		return proto.MachineProblem{}, false
	}
	free := d.total - d.used
	if free >= min(diskLowBytes, d.total/10) {
		return proto.MachineProblem{}, false
	}
	sev := proto.ProblemWarning
	if free < min(diskFullBytes, d.total/40) {
		sev = proto.ProblemCritical
	}
	return proto.MachineProblem{Kind: proto.ProblemDisk, Severity: sev, Used: d.used, Limit: d.total, Mount: d.mount,
		Holds: slices.Clone(holds)}, true
}

// countProblem: 90% of a limit in use is a problem. The processes are critical at the limit (a fork fails there),
// the open files at 98% (reading them takes one, and a start opens a few dozen).
func countProblem(kind proto.MachineProblemKind, c limitReading) (proto.MachineProblem, bool) {
	if c.limit <= 0 || c.used*10 < c.limit*9 {
		return proto.MachineProblem{}, false
	}
	sev := proto.ProblemWarning
	if kind == proto.ProblemProcesses && c.used >= c.limit || kind == proto.ProblemOpenFiles && c.used*50 >= c.limit*49 {
		sev = proto.ProblemCritical
	}
	p := proto.MachineProblem{Kind: kind, Severity: sev, Used: c.used, Limit: c.limit}
	if c.culpritCount >= culpritMin && c.culprit != "" {
		p.Culprit, p.CulpritCount = c.culprit, c.culpritCount
	}
	return p, true
}

// tighter is whichever of a and b is nearer its limit (a reading without a limit loses); b's culprit is kept when a
// has none, since only one of them walked the processes.
func tighter(a, b limitReading) limitReading {
	pick := a
	switch {
	case a.limit <= 0:
		pick = b
	case b.limit > 0 && b.used*a.limit > a.used*b.limit: // b.used/b.limit > a.used/a.limit, without division
		pick = b
	}
	if pick.culpritCount == 0 {
		other := a
		if pick == a {
			other = b
		}
		pick.culprit, pick.culpritCount = other.culprit, other.culpritCount
	}
	return pick
}

// culpritOf is the parent with the most ended, unreaped children among zombies (by parent pid), named by names; the
// lowest pid wins a tie, so the reading does not flap.
func culpritOf(zombies map[int]int, names map[int]string) (string, int) {
	best, count := -1, 0
	for ppid, c := range zombies {
		if c > count || c == count && ppid < best {
			best, count = ppid, c
		}
	}
	if best < 0 {
		return "", 0
	}
	return names[best], count
}
