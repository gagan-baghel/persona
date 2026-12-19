package node

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/node/netdiag"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/sysmon"
)

// Machine health (#20496, docs/server/machines.md "Health problems"): what keeps this computer from running Agents, a
// disk nearly full, the user's processes or the node's open files near their limit (sysmon.Health). It is read inside
// the metrics loop at most every healthEvery and goes out with the sample; nothing else polls. An Agent start reads it
// again, with the start's directory, and is refused with the reason when a critical problem would break it.

const (
	healthEvery = 30 * time.Second
	// healthWorkspaces is how many directories of the latest starts the disks are checked for.
	healthWorkspaces = 8
)

type machineHealth struct {
	mu         sync.Mutex
	at         time.Time
	problems   []proto.MachineProblem
	disks      []proto.DiskSpace // the writable disks of the same read, for the hub's free-disk line
	workspaces []string          // the directories of the latest Agent starts, newest first
	// read and readDisk read the system (sysmon.HealthDisks, sysmon.DiskProblem when nil); tests fake them.
	read     func([]sysmon.HealthPath) ([]proto.MachineProblem, []proto.DiskSpace)
	readDisk func(dir, holds string) (proto.MachineProblem, bool)
}

func (h *machineHealth) readers() (func([]sysmon.HealthPath) ([]proto.MachineProblem, []proto.DiskSpace), func(string, string) (proto.MachineProblem, bool)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	read, readDisk := h.read, h.readDisk
	if read == nil {
		read = sysmon.HealthDisks
	}
	if readDisk == nil {
		readDisk = sysmon.DiskProblem
	}
	return read, readDisk
}

// healthPaths are the directories whose disks matter, the most important first: Persona's runtime directory, the
// directories of the latest starts, the home directory, the temporary directory and, on Linux, the root filesystem
// (the system's services and containers' data, the database of a hub on this computer among them).
func (n *Node) healthPaths() []sysmon.HealthPath {
	home := n.home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	data := n.dir
	if data == "" && home != "" {
		data = filepath.Join(home, ".persona")
	}
	n.health.mu.Lock()
	workspaces := slices.Clone(n.health.workspaces)
	n.health.mu.Unlock()
	return netdiag.HealthPaths(home, data, workspaces)
}

// healthChanges/healthLine are the pure health-log rendering in node/netdiag; the lowercase wrappers keep the root
// refresh loop and its tests on the old entry points.
func healthChanges(before, after []proto.MachineProblem) []string {
	return netdiag.HealthChanges(before, after)
}

func healthLine(p proto.MachineProblem) string { return netdiag.HealthLine(p) }

// machineProblems is the health for the sample taken at now: read again when older than healthEvery.
func (n *Node) machineProblems(now time.Time) []proto.MachineProblem {
	n.health.mu.Lock()
	if !n.health.at.IsZero() && now.Sub(n.health.at) < healthEvery {
		p := n.health.problems
		n.health.mu.Unlock()
		return p
	}
	n.health.mu.Unlock()
	return n.refreshHealth(now)
}

// machineDisks are the writable disks the latest health read saw, with their free space: they go out with the sample
// for the hub's free-disk line, and cost no read of their own.
func (n *Node) machineDisks() []proto.DiskSpace {
	n.health.mu.Lock()
	defer n.health.mu.Unlock()
	return n.health.disks
}

// refreshHealth reads the health now, keeps it for the samples, and logs what appeared, changed or went away.
func (n *Node) refreshHealth(now time.Time) []proto.MachineProblem {
	read, _ := n.health.readers()
	got, disks := read(n.healthPaths())
	n.health.mu.Lock()
	before := n.health.problems
	n.health.problems, n.health.disks, n.health.at = got, disks, now
	n.health.mu.Unlock()
	for _, line := range healthChanges(before, got) {
		n.logf("%s", line)
	}
	return got
}

// noteWorkspace puts dir first among the directories whose disk is checked.
func (n *Node) noteWorkspace(dir string) {
	if dir == "" {
		return
	}
	dir = filepath.Clean(dir)
	n.health.mu.Lock()
	defer n.health.mu.Unlock()
	ws := slices.DeleteFunc(n.health.workspaces, func(d string) bool { return d == dir })
	ws = append([]string{dir}, ws...)
	n.health.workspaces = ws[:min(len(ws), healthWorkspaces)]
}

// startHealthRefusal is the refusal of an Agent start in cwd that a critical problem would break (processes or open
// files at their limit, a full disk holding Persona's data, the home directory or cwd itself); nil when none would.
func (n *Node) startHealthRefusal(ctx context.Context, cwd string) error {
	if cwd != "" && !filepath.IsAbs(cwd) {
		cwd = "" // a launcher's own default directory: the home directory's disk speaks for it
	}
	n.noteWorkspace(cwd)
	problems := n.refreshHealth(time.Now())
	var blocking *proto.MachineProblem
	for i := range problems {
		if problems[i].RefusesStarts() {
			blocking = &problems[i]
			break
		}
	}
	if blocking == nil && cwd != "" {
		_, readDisk := n.health.readers()
		if p, ok := readDisk(cwd, proto.DiskHoldsWorkspace); ok && p.Severity == proto.ProblemCritical {
			blocking = &p
		}
	}
	if blocking == nil {
		return nil
	}
	return refusal(proto.MachineUnhealthy, apierr.MachineProblemText(i18n.From(ctx), *blocking), apierr.MachineProblemData(*blocking))
}
