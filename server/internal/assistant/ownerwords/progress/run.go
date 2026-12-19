package progress

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

// run is the run under way in this process: its lease, its conversation, what it listed, how much of its read budget it
// spent, the read tokens it handed out, and the tasks it wrote. mu guards what tool calls change.
type run struct {
	id      string
	asked   bool
	awayFor time.Duration
	started time.Time
	lang    i18n.Lang

	mu           sync.Mutex
	lease        *db.ManagerBackgroundLease
	renewed      time.Time
	last         time.Time
	machine      string
	conversation string
	tasks        []*listed
	waiting      []*listed
	used         int
	tokens       map[string]readMark
	written      map[string]bool
	failed       bool
	ended        bool
	// ready is closed once the run's conversation started (or could not): its first tool call may come before the
	// start returns.
	ready chan struct{}
	// finished lets the run's own conversation ask the loop to archive it after the tool has returned.
	finished chan struct{}
}

// listed is one task a run lists: the task as the database has it, the owner's recent lines on it (with their
// responses), its sessions, and when its newest activity was.
type listed struct {
	task     db.ProgressTask
	lines    []db.ProgressLine
	sessions []listedSession
	activity time.Time
}

// listedSession is one of a task's sessions: as linked, as its computer lists it (known false when it does not), the
// cursor a run left on it (have false for none), and whether it has turns no run has read.
type listedSession struct {
	db.TriageTaskSession
	live  proto.Session
	known bool
	from  cursor
	have  bool
	moved bool
}

// readMark is how far one read reached in each session of its task, kept under its token until a write commits it.
type readMark struct {
	task      string
	positions map[string]cursor
}

// counts is how many tasks the run reads and how many it leaves for the next one.
func (r *run) counts() (int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.tasks), len(r.waiting)
}

// newRunID names a run.
func newRunID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "run_" + hex.EncodeToString(b)
}

// begin is one run: it takes the lease, runs a triage round, lists the tasks with new activity, shows the card and
// starts the run's conversation with its brief. A run nobody asked for and with nothing to tell ends at once, showing
// nothing.
func (p *Progress) begin(ctx context.Context, k kick) {
	if ctx.Err() != nil {
		return
	}
	st := p.store()
	if st == nil {
		return
	}
	p.mu.Lock()
	busy := p.run != nil
	p.mu.Unlock()
	if busy {
		return
	}
	lease, err := withTimeout(ctx, func(ctx context.Context) (*db.ManagerBackgroundLease, error) {
		return st.AcquireManagerBackgroundLease(ctx, leaseName, p.holder, quietMost)
	})
	if err != nil || lease == nil {
		if err != nil {
			p.host.Logf("assistant: owner words progress: lease: %v", err)
		}
		return // another process runs one
	}
	now := time.Now().UTC()
	r := &run{id: newRunID(), asked: k.asked, awayFor: k.away, started: now, lang: p.host.Lang(ctx), lease: lease,
		renewed: now, last: now, tokens: map[string]readMark{},
		written: map[string]bool{}, ready: make(chan struct{}), finished: make(chan struct{}, 1)}
	defer close(r.ready)
	p.mu.Lock()
	p.run = r
	p.mu.Unlock()
	p.host.Logf("assistant: owner words progress: run %s starts (%s)", r.id, r.why())
	if k.asked {
		p.showCard(ctx, r) // feedback at once: the card says it is reading
	}
	if p.triage != nil {
		if rep, err := p.triage.Now(ctx); err != nil && !errors.Is(err, modapi.ErrOwnerUtteranceTriageUnavailable) {
			p.host.Logf("assistant: owner words progress: triage round: %v", err)
		} else if err == nil && rep != (modapi.OwnerUtteranceTriageReport{}) {
			p.host.Logf("assistant: owner words progress: triage round sorted %d, %d left", rep.Attached+rep.Opened+rep.NotTask+rep.Unsure, rep.Left)
		}
	}
	note := p.loadState(ctx)
	tasks, waiting, err := p.list(ctx, st, note)
	if err != nil {
		p.host.Logf("assistant: owner words progress: list: %v", err)
	}
	r.mu.Lock()
	r.tasks, r.waiting, r.failed = tasks, waiting, err != nil
	r.mu.Unlock()
	p.host.Logf("assistant: owner words progress: run %s lists %d tasks, leaves %d for the next run", r.id, len(tasks), len(waiting))
	confirm, _ := p.confirmations(ctx, st)
	if !k.asked && len(tasks) == 0 && len(confirm.tasks)+len(confirm.lines) == 0 {
		p.end(ctx, "nothing new")
		return
	}
	if !p.hasCard(r) {
		p.showCard(ctx, r)
	} else {
		p.drawCard(ctx, r)
	}
	if len(tasks) == 0 {
		p.end(ctx, "nothing to read")
		return
	}
	brief, err := p.brief(r, tasks, waiting, note)
	if err == nil {
		var machine, conversation string
		machine, conversation, err = p.host.StartConversation(ctx, brief, briefSource(r.lang), title(r.lang))
		r.mu.Lock()
		r.machine, r.conversation = machine, conversation
		r.mu.Unlock()
	}
	if err != nil {
		p.host.Logf("assistant: owner words progress: run %s: start its conversation: %v", r.id, err)
		r.mu.Lock()
		r.failed = true
		r.mu.Unlock()
		p.end(ctx, "no conversation")
		return
	}
	p.host.Logf("assistant: owner words progress: run %s reads in conversation %s", r.id, short(r.conversation))
}

// why names what asked for r, for the log.
func (r *run) why() string {
	if r.asked {
		return "asked"
	}
	return "back after " + r.awayFor.Round(time.Minute).String()
}

// lapse ends the run under way when it stayed quiet longer than quietMost: its lease lapses with it.
func (p *Progress) lapse(ctx context.Context) {
	p.mu.Lock()
	r := p.run
	p.mu.Unlock()
	if r == nil {
		return
	}
	r.mu.Lock()
	quiet := time.Since(r.last) > quietMost
	r.mu.Unlock()
	if quiet {
		p.end(ctx, "quiet")
	}
}

// end ends the run under way: its card's last drawing, its conversation archived, the last run noted, its lease
// released.
func (p *Progress) end(ctx context.Context, why string) {
	p.mu.Lock()
	r := p.run
	p.run = nil
	p.mu.Unlock()
	if r == nil {
		return
	}
	// Once a run owns a lease, write its ending and release the lease even if the job was cancelled mid-step.
	ctx = context.WithoutCancel(ctx)
	r.mu.Lock()
	r.ended = true
	machine, conversation, lease := r.machine, r.conversation, r.lease
	r.mu.Unlock()
	if p.hasCard(r) {
		p.drawCard(ctx, r)
	}
	if conversation != "" {
		if _, err := p.host.ArchiveConversation(ctx, machine, conversation); err != nil {
			p.host.Logf("assistant: owner words progress: run %s: archive its conversation: %v", r.id, err)
		}
	}
	p.updateState(ctx, func(s *state) {
		s.LastRun = &lastRun{ID: r.id, Started: r.started, Ended: time.Now().UTC(), Machine: machine, Conversation: conversation}
	})
	if st := p.store(); st != nil && lease != nil {
		if _, err := withTimeout(ctx, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, st.ReleaseManagerBackgroundLease(ctx, lease)
		}); err != nil {
			p.host.Logf("assistant: owner words progress: release: %v", err)
		}
	}
	p.host.Logf("assistant: owner words progress: run %s ends (%s)", r.id, why)
}

// list is the tasks with new activity, by cursors only: an open task is listed when one of its sessions has turns no
// run has read, or a recent line of the owner's on it has no response yet. Newest activity first; the first tasksMost
// are read now, the rest wait.
func (p *Progress) list(ctx context.Context, st Store, note state) ([]*listed, []*listed, error) {
	tasks, err := withTimeout(ctx, func(ctx context.Context) ([]db.ProgressTask, error) { return st.ProgressTasks(ctx, tasksRead) })
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	live := p.liveSessions(ctx, tasks)
	var candidates []*listed
	var withLines []string
	for _, t := range tasks {
		l := &listed{task: t}
		for _, s := range t.Sessions {
			ls := listedSession{TriageTaskSession: s}
			ls.live, ls.known = live[sessionKey(s.MachineID, s.SessionID)]
			ls.from, ls.have = note.Sessions[sessionKey(s.MachineID, s.SessionID)]
			ls.moved = ls.known && moved(ls.live, ls.from, ls.have, now)
			if ls.moved {
				l.activity = latest(l.activity, ls.live.UpdatedAt)
			}
			l.sessions = append(l.sessions, ls)
		}
		if !t.LastAt.IsZero() && now.Sub(t.LastAt) <= linesSince {
			withLines = append(withLines, t.ID)
		}
		candidates = append(candidates, l)
	}
	lines, err := withTimeout(ctx, func(ctx context.Context) ([]db.ProgressLine, error) {
		return st.ProgressLines(ctx, withLines, now.Add(-linesSince), linesPerTask)
	})
	if err != nil {
		return nil, nil, err
	}
	byTask := map[string][]db.ProgressLine{}
	for _, l := range lines {
		byTask[l.TaskID] = append(byTask[l.TaskID], l)
	}
	var out []*listed
	for _, l := range candidates {
		l.lines = byTask[l.task.ID]
		unanswered := false
		for _, line := range l.lines {
			if line.Response.Kind == "" {
				unanswered = true
				l.activity = latest(l.activity, line.At)
			}
		}
		if unanswered || slices.ContainsFunc(l.sessions, func(s listedSession) bool { return s.moved }) {
			out = append(out, l)
		}
	}
	slices.SortStableFunc(out, func(a, b *listed) int {
		return cmp.Or(b.activity.Compare(a.activity), cmp.Compare(a.task.ID, b.task.ID))
	})
	if len(out) > tasksMost {
		return out[:tasksMost], out[tasksMost:], nil
	}
	return out, nil, nil
}

// moved says a session has turns no run has read: its rev moved past the cursor (or, from a computer that gives no rev,
// it was updated after the cursor); with no cursor, it was updated within firstFloor.
func moved(live proto.Session, from cursor, have bool, now time.Time) bool {
	if !have {
		return now.Sub(live.UpdatedAt) <= firstFloor
	}
	if live.Rev != 0 && from.Rev != 0 {
		return live.Rev != from.Rev
	}
	return live.UpdatedAt.After(from.At)
}

// liveSessions are the tasks' sessions as their computers list them now, by sessionKey; a computer that cannot say
// lists none (its sessions are then not counted as moved).
func (p *Progress) liveSessions(ctx context.Context, tasks []db.ProgressTask) map[string]proto.Session {
	machines := map[string]bool{}
	for _, t := range tasks {
		for _, s := range t.Sessions {
			machines[s.MachineID] = true
		}
	}
	out := map[string]proto.Session{}
	for _, m := range slices.Sorted(func(yield func(string) bool) {
		for m := range machines {
			if !yield(m) {
				return
			}
		}
	}) {
		list, err := p.host.Sessions(ctx, m)
		if err != nil {
			continue
		}
		for _, c := range list {
			out[sessionKey(m, c.SessionID)] = c
		}
	}
	return out
}

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// short is the first 8 characters of an id, for the log.
func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// current is the run under way, when call comes from its conversation; otherwise ErrOwnerWordsProgressNotRun. A call
// that comes while the run's conversation is still starting waits for the start.
func (p *Progress) current(ctx context.Context, call modapi.ToolCall) (*run, error) {
	p.mu.Lock()
	r := p.run
	p.mu.Unlock()
	if r == nil {
		return nil, modapi.ErrOwnerWordsProgressNotRun
	}
	select {
	case <-r.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(startWait):
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended || r.conversation == "" || string(call.Session) != r.conversation || r.machine != "" && string(call.Machine) != r.machine {
		return nil, modapi.ErrOwnerWordsProgressNotRun
	}
	r.last = time.Now()
	return r, nil
}

// renew keeps the run's lease while its conversation works: at most every renewEvery.
func (p *Progress) renew(ctx context.Context, r *run) {
	st := p.store()
	r.mu.Lock()
	due := time.Since(r.renewed) >= renewEvery
	if due {
		r.renewed = time.Now()
	}
	lease := r.lease
	r.mu.Unlock()
	if !due || st == nil || lease == nil {
		return
	}
	if _, err := withTimeout(ctx, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, st.RenewManagerBackgroundLease(ctx, lease, quietMost)
	}); err != nil {
		p.host.Logf("assistant: owner words progress: renew: %v", err)
	}
}

// task is the listed task id of r, or nil.
func (r *run) task(id string) *listed {
	for _, l := range r.tasks {
		if l.task.ID == id {
			return l
		}
	}
	return nil
}
