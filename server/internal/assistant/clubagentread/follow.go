package clubagentread

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// FollowAfterDone is how long a finished run's session is still read for a later reply. A personal Agent may answer
	// first with a short acknowledgement and post its real result from a background job hours later: that
	// acknowledgement reads like any reply, so a finished run is not the end of what the session can say.
	FollowAfterDone = 12 * time.Hour
	// AfterDoneEvery is how often a finished run's session is read in that window: rarely, as nothing is expected of it.
	AfterDoneEvery = 5 * time.Minute
)

// Host is what the Follower needs of the to-dos that follow personal Agent runs and of the club connector.
type Host interface {
	// Run is the external run of open to-do id; false when the to-do is gone, finished or follows no run.
	Run(id string) (assistantwire.TodoExternalRun, bool)
	// Read is the session's latest turn as club_agent_read gives it; false: it could not be read.
	Read(ctx context.Context, key string) (proto.ToolResult, bool)
	// Put writes run on to-do id: link links it to a to-do that follows no run, else it moves the run it follows.
	Put(ctx context.Context, id string, run assistantwire.TodoExternalRun, link bool) error
	// Clear unlinks to-do id's run.
	Clear(ctx context.Context, id string) error
	// At is a run update's time for to-do id: now, strictly after the run's last update.
	At(id string) time.Time
	// Summary is a reply as a run's summary.
	Summary(reply string) string
	Logf(format string, args ...any)
}

// Follower is the memory of the personal Agent runs followed on to-dos: when each session's current stretch started,
// what was last read of it, and the finished runs still read for a later reply. The zero Follower is ready to use and
// is what a restarted manager has: it then reads from the runs alone.
type Follower struct {
	mu      sync.Mutex
	started map[string]time.Time
	seen    map[string]Turn
	after   map[string]afterDone
}

// afterDone is a finished run still read for a later reply: the latest message when it finished (unknown after a
// restart, when the run's summary and time stand in for it) and when the session was last read.
type afterDone struct {
	mark   string
	known  bool
	readAt time.Time
}

func (f *Follower) init() {
	if f.started == nil {
		f.started, f.seen, f.after = map[string]time.Time{}, map[string]Turn{}, map[string]afterDone{}
	}
}

// Stretch notes that session key started a new stretch of work at at (a send, or a run followed again).
func (f *Follower) Stretch(key string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.init()
	f.started[key] = at
	delete(f.seen, key)
	delete(f.after, key)
}

// Poll reads the session of each to-do in ids whose run is running or waiting and moves the run on. It also reads,
// every AfterDoneEvery, the session of each run that finished within FollowAfterDone, so a reply posted after the run
// was taken as done, or the session working again, follows the to-do again instead of being lost.
func (f *Follower) Poll(ctx context.Context, h Host, ids []string, now time.Time) {
	var active, finished []string
	runs := map[string]assistantwire.TodoExternalRun{}
	keep := map[string]bool{}
	for _, id := range ids {
		run, ok := h.Run(id)
		switch {
		case !ok:
		case run.Status == assistantwire.TodoExternalRunStatusRunning || run.Status == assistantwire.TodoExternalRunStatusWaiting:
			active, runs[id] = append(active, id), run
		case run.Status == assistantwire.TodoExternalRunStatusDone && now.Sub(run.UpdatedAt) < FollowAfterDone:
			finished, runs[id], keep[string(run.RunID)] = append(finished, id), run, true
		}
	}
	f.mu.Lock()
	f.init()
	for key := range f.after {
		if !keep[key] {
			delete(f.after, key) // its window ended, its to-do finished, or another run took its place
		}
	}
	f.mu.Unlock()
	for _, id := range active {
		if ctx.Err() != nil {
			return
		}
		f.pollActive(ctx, h, id, runs[id], now)
	}
	for _, id := range finished {
		if ctx.Err() != nil {
			return
		}
		f.pollFinished(ctx, h, id, runs[id], now)
	}
}

func (f *Follower) pollActive(ctx context.Context, h Host, id string, run assistantwire.TodoExternalRun, now time.Time) {
	key := string(run.RunID)
	res, ok := h.Read(ctx, key)
	if !ok {
		return
	}
	f.mu.Lock()
	f.init()
	since, known := f.started[key]
	if !known {
		since = run.UpdatedAt // a manager that restarted: the stretch began no later than the run's last update
	}
	f.mu.Unlock()
	if obs, explicit, ok := Observe(res, since); ok {
		f.advance(ctx, h, id, run, obs, explicit, now)
	}
}

// advance moves a running or waiting run to what its session was read as. A finished run is remembered for
// FollowAfterDone with the message it finished on; failed and cancelled runs are forgotten.
func (f *Follower) advance(ctx context.Context, h Host, id string, run assistantwire.TodoExternalRun, obs Turn, explicit bool, now time.Time) {
	key := string(run.RunID)
	f.mu.Lock()
	f.init()
	last, seen := f.seen[key]
	f.seen[key] = obs
	f.mu.Unlock()
	if obs.status == run.Status {
		return
	}
	// A reply read off the turn may still be streaming: it counts once two reads in a row show the same text.
	if !explicit && obs.status == assistantwire.TodoExternalRunStatusDone && (!seen || !last.Same(obs)) {
		return
	}
	next := assistantwire.TodoExternalRun{Source: run.Source, RunID: run.RunID, Status: obs.status, UpdatedAt: h.At(id)}
	if obs.status != assistantwire.TodoExternalRunStatusRunning {
		next.Summary = h.Summary(obs.reply)
	}
	if err := h.Put(ctx, id, next, false); err != nil {
		h.Logf("club agent %s: %s on to-do %s: %v", key, obs.status, id, err)
		return
	}
	if next.Status == assistantwire.TodoExternalRunStatusRunning || next.Status == assistantwire.TodoExternalRunStatusWaiting {
		return
	}
	f.mu.Lock()
	delete(f.started, key)
	delete(f.seen, key)
	delete(f.after, key)
	if next.Status == assistantwire.TodoExternalRunStatusDone {
		f.after[key] = afterDone{mark: obs.mark, known: true, readAt: now}
	}
	f.mu.Unlock()
}

// pollFinished reads a finished run's session when it is due and, when the session said something after the run
// finished, follows it again on the to-do (reopen) and moves it on from that read.
func (f *Follower) pollFinished(ctx context.Context, h Host, id string, run assistantwire.TodoExternalRun, now time.Time) {
	key := string(run.RunID)
	f.mu.Lock()
	f.init()
	after := f.after[key]
	if now.Sub(after.readAt) < AfterDoneEvery {
		f.mu.Unlock()
		return
	}
	after.readAt = now // a session that cannot be read is not asked again before the next turn either
	f.after[key] = after
	f.mu.Unlock()
	res, ok := h.Read(ctx, key)
	if !ok {
		return
	}
	obs, explicit, ok := Observe(res, time.Time{})
	if !ok {
		return
	}
	if !lateTurn(h, run, after, obs, explicit) {
		if !after.known {
			f.mu.Lock()
			if cur, ok := f.after[key]; ok && !cur.known {
				cur.mark, cur.known = obs.mark, true
				f.after[key] = cur
			}
			f.mu.Unlock()
		}
		return
	}
	since := run.UpdatedAt.Truncate(time.Second)
	if !obs.at.IsZero() && obs.at.Before(since) {
		since = obs.at // the connector's clock behind the hub's: the late reply still counts for the new stretch
	}
	reopened, ok := f.reopen(ctx, h, id, run, since)
	if !ok {
		return
	}
	if obs, explicit, ok = Observe(res, since); ok {
		f.advance(ctx, h, id, reopened, obs, explicit, now)
	}
}

// lateTurn: a finished run's session, read again, says something after the run finished. The connector says it is
// working, waiting or failed again; or its latest reply is not the one the run finished on (by the message read then,
// or after a restart by the run's summary and time). The owner's own message is no reply.
func lateTurn(h Host, run assistantwire.TodoExternalRun, after afterDone, obs Turn, explicit bool) bool {
	if obs.status != assistantwire.TodoExternalRunStatusDone {
		return explicit
	}
	if strings.TrimSpace(obs.reply) == "" {
		return false
	}
	if after.known {
		return obs.mark != after.mark
	}
	return h.Summary(obs.reply) != run.Summary && (obs.at.IsZero() || !obs.at.Before(run.UpdatedAt.Truncate(time.Second)))
}

// reopen follows a finished run again as running, the way a new send to its session does (a terminal run never moves
// back, so it is unlinked and linked again), as a stretch that began at since. false: the to-do moved on meanwhile
// (finished, or a send or a person changed its run) or the run could not be linked.
func (f *Follower) reopen(ctx context.Context, h Host, id string, run assistantwire.TodoExternalRun, since time.Time) (assistantwire.TodoExternalRun, bool) {
	key := string(run.RunID)
	if cur, ok := h.Run(id); !ok || cur != run {
		return assistantwire.TodoExternalRun{}, false
	}
	if err := h.Clear(ctx, id); err != nil {
		h.Logf("club agent %s: reopen on to-do %s: %v", key, id, err)
		return assistantwire.TodoExternalRun{}, false
	}
	next := assistantwire.TodoExternalRun{Source: run.Source, RunID: run.RunID, Status: assistantwire.TodoExternalRunStatusRunning, UpdatedAt: h.At(id)}
	if err := h.Put(ctx, id, next, true); err != nil {
		h.Logf("club agent %s: reopen on to-do %s: %v", key, id, err)
		return assistantwire.TodoExternalRun{}, false
	}
	f.Stretch(key, since)
	h.Logf("club agent %s: the session spoke after its run finished; following it again on to-do %s", key, id)
	return next, true
}

// StartedKey is the session_key a club_agent_start result names (the connector answers with a line and the new
// session as JSON).
func StartedKey(res proto.ToolResult) string {
	for _, c := range res.Content {
		text := c.Text
		for i := strings.IndexByte(text, '{'); i >= 0; {
			var v struct {
				SessionKey string `json:"session_key"`
			}
			if json.NewDecoder(strings.NewReader(text[i:])).Decode(&v) == nil && strings.TrimSpace(v.SessionKey) != "" {
				return strings.TrimSpace(v.SessionKey)
			}
			next := strings.IndexByte(text[i+1:], '{')
			if next < 0 {
				break
			}
			i += next + 1
		}
	}
	return ""
}
