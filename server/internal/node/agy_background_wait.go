package node

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec/agy"
	"github.com/nwverse/persona/server/internal/proto"
)

type agyIdleObservation struct {
	companion int
	at, since time.Time
}

// agyWorkerIdleSince shares the node's process snapshots. Any activity under a shared ACP worker
// resets the observation. The companion itself also does unrelated work, so its CPU is excluded.
func (w *bgWatch) agyWorkerIdleSince(companion, worker int, at time.Time, claudes func() []claudeProc) time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.refreshLocked(at, claudes)
	last := w.agyIdle[worker]
	if last.companion == companion && last.at.Equal(w.at) {
		return last.since
	}
	current := agyIdleObservation{companion: companion, at: w.at}
	if agyWorkerQuiet(companion, worker, w.now, w.prev) {
		current.since = w.at.Add(-w.window)
		if last.companion == companion && last.at.Equal(current.since) && !last.since.IsZero() {
			current.since = last.since
		}
	}
	if w.agyIdle == nil {
		w.agyIdle = make(map[int]agyIdleObservation)
	}
	w.agyIdle[worker] = current
	return current.since
}

func agyWorkerQuiet(companion, worker int, now, prev map[int]psRow) bool {
	if now[worker].ppid != companion || prev[worker].ppid != companion || now[worker].age < prev[worker].age {
		return false
	}
	current, previous := agyCommandProcesses(worker, now), agyCommandProcesses(worker, prev)
	if len(current) == 0 || len(current) != len(previous) {
		return false
	}
	for pid, proc := range current {
		prior, ok := previous[pid]
		if !ok || proc.cpu != prior.cpu || proc.age < prior.age || proc.ppid != prior.ppid || proc.args != prior.args {
			return false
		}
	}
	return true
}

func agyCommandProcesses(worker int, rows map[int]psRow) map[int]psRow {
	children := make(map[int][]int)
	for pid, row := range rows {
		children[row.ppid] = append(children[row.ppid], pid)
	}
	procs := make(map[int]psRow)
	queue := children[worker]
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if _, seen := procs[pid]; seen || pid == worker {
			continue
		}
		procs[pid] = rows[pid]
		queue = append(queue, children[pid]...)
	}
	return procs
}

func (n *Node) setAgyBackgroundWait(s *proto.Session, conversation string, tasks agyBackgroundTasks, at time.Time) {
	if s.Starting || (s.Status != proto.StatusDone && s.Status != proto.StatusIdle) ||
		len(s.Background) >= maxRuntimeBackground {
		return
	}
	hasShell, intentionalWait := false, false
	for task := range s.BlockingBackground() {
		kind, matched := tasks.FiniteShellKind(task.ID)
		if !matched || task.Kind != proto.BackgroundTaskKindShell || task.StartedAt.IsZero() {
			return
		}
		hasShell = true
		intentionalWait = intentionalWait || kind == agy.WaitKind
	}
	if !hasShell {
		return
	}
	id := agyAgent + "-" + conversation
	h := n.runtimes.ownerOf(id)
	if h == nil {
		return
	}
	h.mu.Lock()
	companion, worker := h.pid, h.agyACPPIDs[id]
	h.mu.Unlock()
	if companion <= 0 || worker <= 0 || companion == worker {
		return
	}
	idle := n.bgWait.agyWorkerIdleSince(companion, worker, at, n.liveClaudes)
	if idle.IsZero() {
		return
	}

	brain, err := agyBrain(n.agyRootKnownFor(conversation), conversation)
	if err != nil {
		return
	}
	defer brain.Close()
	var output time.Time
	for task := range s.BlockingBackground() {
		name, _ := strings.CutPrefix(string(task.ID), conversation+"/")
		info, err := brain.Lstat(filepath.Join(".system_generated", "tasks", name+".log"))
		if err != nil || !info.Mode().IsRegular() {
			return
		}
		output = latest(output, latest(info.ModTime(), task.StartedAt))
	}
	s.BackgroundWaiting = at.Sub(output) >= bgOutputQuiet
	if quiet := latest(idle, output); s.BackgroundWaiting && !intentionalWait && at.Sub(quiet) >= bgStallAfter {
		s.BackgroundWaiting = false
		s.BackgroundStalledSince = proto.UnixTime32Of(quiet)
	}
}
