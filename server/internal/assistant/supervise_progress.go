package assistant

import (
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/stallpolicy"
	"github.com/nwverse/persona/server/internal/assistant/supervisepure"
	taskprojection "github.com/nwverse/persona/server/internal/assistant/task/projection"
	"github.com/nwverse/persona/server/internal/proto"
)

// The no_progress signal (#10089): a supervised task's agent keeps its session moving, so `stalled` never comes, but
// what it does is only waiting, polling or the same command again, with no real progress. `stalled` reads whether the
// transcript moved; this reads what moved it.
//
// Progress starts a new stretch: a report_to_supervisor with evidence or a later step (reportNow), a done_when
// criterion whose state or evidence changed (recordCriterionReports), the agent's own plan with more steps done or
// another current step, a tool call that changes something (an edit, a write, a commit, a push, a PR opened or merged,
// a release, a deploy), a real build or test, and a message from the user or the supervisor. Transcript writes, reports
// without evidence and reading or searching are not progress by themselves.
//
// Each tool call the hub sees (a new ActivityAt, from the session lists and the supervision pass) counts once when it
// is a wait, or as a repeated neutral read. A different neutral read is kept out of the denominator. A call is a wait
// when its activity is waiting (sleep, until, while, wait, ScheduleWakeup, Monitor, background output), checking CI,
// a GitHub read after an open delivery PR exists or when the same line repeats, or when it says the same as an earlier
// call of the stretch. The signal comes for a working agent once the stretch is supervisepure.SpinAfter old, the hub saw at least
// superviseSpinCalls calls in it, at least four in five were waits, and the latest one is recent (an agent that went
// silent is `stalled`'s).
//
// The watch is in memory: after a manager restart a stretch starts over, so the signal can come later, never sooner.

var (
	// superviseSpinCalls is the least number of tool calls the hub must have seen in the stretch.
	superviseSpinCalls = 4
	// supervisePostPRSpin is the shorter no-progress window once an open delivery PR is in hand or was created.
	supervisePostPRSpin = 10 * time.Minute
	// superviseSpinIdle is how long an agent's watch is kept after it was last seen in a list.
	superviseSpinIdle = 6 * time.Hour
)

type progressBook struct {
	mu sync.Mutex
	m  map[[2]string]*supervisepure.SpinWatch
}

// watchLocked is k's watch, made on first sight (b.mu held).
func (b *progressBook) watchLocked(k [2]string, now time.Time) *supervisepure.SpinWatch {
	if b.m == nil {
		b.m = map[[2]string]*supervisepure.SpinWatch{}
	}
	w := b.m[k]
	if w == nil {
		w = supervisepure.NewSpinWatch(now)
		b.m[k] = w
	}
	w.MarkSeen(now)
	return w
}

// observeProgress takes in what c shows now: a plan that moved, background workflow/subagent/task progress,
// and a tool call not seen yet.
func (s *Service) observeProgress(c proto.Session, now time.Time) {
	if c.SessionID == "" || c.Assistant {
		return
	}
	b := &s.supervise.progress
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.watchLocked([2]string{c.MachineID, c.SessionID}, now)
	w.Observe(c, now, taskprojection.WorkflowRunning)
}

// observeProgressForTask binds the task's post-PR context before observing its session's new activity. The
// supervision prepare pass must use this, not observeProgress, when the same session may be shared by more than one
// task.
func (s *Service) observeProgressForTask(t Todo, c proto.Session, now time.Time) {
	if c.SessionID == "" || c.Assistant {
		return
	}
	b := &s.supervise.progress
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.watchLocked([2]string{c.MachineID, c.SessionID}, now)
	w.BindDelivery(openDeliveryPR(t))
	w.Observe(c, now, taskprojection.WorkflowRunning)
}

func (s *Service) lastProgressAt(machine, session string) time.Time {
	if session == "" {
		return time.Time{}
	}
	b := &s.supervise.progress
	b.mu.Lock()
	defer b.mu.Unlock()
	if w := b.m[[2]string{machine, session}]; w != nil {
		return w.Latest(time.Time{}, false)
	}
	return time.Time{}
}

// progressMade: machine/session made progress, or was told something (a new stretch begins).
func (s *Service) progressMade(machine, session string, now time.Time) {
	if session == "" {
		return
	}
	b := &s.supervise.progress
	b.mu.Lock()
	b.watchLocked([2]string{machine, session}, now).Restart(now)
	b.mu.Unlock()
}

// progressReported: a report_to_supervisor is progress when it carries evidence or names a later step.
func (s *Service) progressReported(machine, session string, evidence, step int, now time.Time) {
	if session == "" {
		return
	}
	b := &s.supervise.progress
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.watchLocked([2]string{machine, session}, now)
	w.Report(now, evidence, step)
}

// progressSessions forgets the watches of machine's sessions the list no longer has, and of any not seen for long.
// It deliberately does not observe activity: a session list has no task context, and a session-level post-PR flag
// must not classify a new ActivityAt before the supervision prepare pass can bind it to a task.
func (s *Service) progressSessions(d DeviceSessions, now time.Time) {
	listed := make(map[string]bool, len(d.Sessions))
	for _, c := range d.Sessions {
		listed[c.SessionID] = true
	}
	b := &s.supervise.progress
	b.mu.Lock()
	for k, w := range b.m {
		if k[0] == d.MachineID && !listed[k[1]] || w.Expired(now, superviseSpinIdle) {
			delete(b.m, k)
		}
	}
	for _, c := range d.Sessions {
		if w := b.m[[2]string{d.MachineID, c.SessionID}]; w != nil {
			w.MarkSeen(now)
		}
	}
	b.mu.Unlock()
}

// noProgressKey names a stretch: the session and when it began.
func noProgressKey(session string, since time.Time) string {
	return supervisepure.SpinKey(session, since)
}

// noProgressSignal: c, an agent of supervised task t, works but has only waited since its last progress.
func (s *Service) noProgressSignal(t Todo, c proto.Session, now time.Time) (superviseSignal, bool) {
	if t.Supervision == nil || c.Assistant || c.State != proto.StateWorking {
		return superviseSignal{}, false
	}
	b := &s.supervise.progress
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.watchLocked([2]string{c.MachineID, c.SessionID}, now)
	w.BindDelivery(openDeliveryPR(t))
	w.Observe(c, now, taskprojection.WorkflowRunning)
	if taskprojection.AliveBackgroundWork(c, now) {
		return superviseSignal{}, false
	}
	if stallpolicy.Active(t.Supervision.QuietUntil, now) {
		// Inside an Agent-declared quiet window the wait/repeat stretch is expected, not a no-progress fault.
		return superviseSignal{}, false
	}
	expect := t.Supervision.ExpectMinutes
	since, calls, waits, ok := w.Check(now, superviseSpinCalls, supervisepure.SpinAfter(expect), supervisePostPRSpin, stallAfter(expect))
	if !ok {
		return superviseSignal{}, false
	}
	g := superviseSignal{Todo: t.ID, Kind: sigNoProgress, Key: noProgressKey(c.SessionID, since), Machine: c.MachineID,
		Session: c.SessionID, Minutes: int(now.Sub(since).Minutes()), Calls: calls, Waits: waits, Detail: w.TopLines(3)}
	return g, true
}

// openDeliveryPR reports whether t has a delivery PR whose current state is open or not yet known.
func openDeliveryPR(t Todo) bool {
	if t.PRURL == "" {
		return false
	}
	p := t.PRStatus
	if p == nil {
		return true
	}
	if p.URL != "" && !sameReplyPR(p.URL, t.PRURL) {
		return false
	}
	return p.State == "" || p.State == "open"
}

// noProgressHolds: g's stretch is still the one its agent is in (no progress came while it waited to go out).
func (s *Service) noProgressHolds(g superviseSignal) bool {
	b := &s.supervise.progress
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.m[[2]string{g.Machine, g.Session}]
	return w != nil && w.Matches(g.Key, g.Session)
}
