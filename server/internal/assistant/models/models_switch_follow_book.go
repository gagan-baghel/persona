package models

import (
	"context"
	"maps"
	"sync"
	"time"
)

// The follow book: the conversations Switch all models made follow the defaults (follow_defaults). Dropping a
// conversation's own model is not enough for an ordinary conversation: without a pick, its next message keeps the
// launcher and model it already runs (Service.resolveSendModel). The main conversation, the supervisors and a scheduled
// task's conversation follow Model configuration on every message; a conversation in this book does too, until a model
// is picked for it again (UpdateModelPick drops its mark). A conversation whose defaults run another kind of agent is
// marked only when assistant.follow_defaults_across_agents is on (follow_handoff.go); otherwise it keeps its own agent.

// FollowDefaultsKey is the book's key in the manager's settings: session id → where and when it was marked.
const FollowDefaultsKey = "assistant.follow_defaults"

// maxFollowMarks bounds the book like the conversation picks: the oldest marks go first.
const maxFollowMarks = 512

type followMark struct {
	MachineID string    `json:"machine_id"`
	At        time.Time `json:"at"`
}

// followBook is the marks in memory, read from the store once. m is replaced, never changed in place; write is held
// over the store's write, which readers never wait on.
type followBook struct {
	mu     sync.Mutex
	write  sync.Mutex
	loaded bool
	m      map[string]followMark
}

func (c *Component) followMarks(ctx context.Context) (map[string]followMark, bool) {
	b := &c.follow
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loaded {
		return b.m, true
	}
	st := c.host.Store()
	if st == nil {
		return nil, false
	}
	m := map[string]followMark{}
	if _, err := st.Setting(ctx, FollowDefaultsKey, &m); err != nil {
		return nil, false
	}
	if m == nil {
		m = map[string]followMark{}
	}
	b.m, b.loaded = m, true
	return m, true
}

// FollowsDefaults says whether conversation sid on machine follows the defaults because Switch all models made it.
// An unreadable book marks nothing: the conversation then keeps what it runs.
func (c *Component) FollowsDefaults(ctx context.Context, machine, sid string) bool {
	marks, ok := c.followMarks(ctx)
	if !ok {
		return false
	}
	m, had := marks[sid]
	return had && m.MachineID == machine
}

// updateFollowMarks applies change to a copy of the book and saves it when change says something changed.
func (c *Component) updateFollowMarks(ctx context.Context, change func(map[string]followMark) bool) error {
	st := c.host.Store()
	if st == nil {
		return nil
	}
	b := &c.follow
	b.write.Lock()
	defer b.write.Unlock()
	cur, ok := c.followMarks(ctx)
	if !ok {
		return nil // nothing is written over a book that cannot be read
	}
	next := maps.Clone(cur)
	if !change(next) {
		return nil
	}
	for len(next) > maxFollowMarks {
		oldest := ""
		for id, m := range next {
			if oldest == "" || m.At.Before(next[oldest].At) {
				oldest = id
			}
		}
		delete(next, oldest)
	}
	if err := st.PutSetting(ctx, FollowDefaultsKey, next); err != nil {
		return err
	}
	b.mu.Lock()
	b.m = next
	b.mu.Unlock()
	return nil
}

// markFollowDefaults marks each conversation (session id → machine) as following the defaults.
func (c *Component) markFollowDefaults(ctx context.Context, conversations map[string]string, at time.Time) error {
	if len(conversations) == 0 {
		return nil
	}
	return c.updateFollowMarks(ctx, func(next map[string]followMark) bool {
		changed := false
		for sid, machine := range conversations {
			if old, had := next[sid]; !had || old.MachineID != machine {
				next[sid], changed = followMark{MachineID: machine, At: at}, true
			}
		}
		return changed
	})
}

// DropFollowMark takes conversation sid's mark away: a model was picked for it again, in the pick book or, for a
// conversation switched to another agent, on its segment.
func (c *Component) DropFollowMark(ctx context.Context, sid string) {
	if marks, ok := c.followMarks(ctx); !ok || marks[sid] == (followMark{}) {
		return
	}
	if err := c.updateFollowMarks(ctx, func(next map[string]followMark) bool {
		_, had := next[sid]
		delete(next, sid)
		return had
	}); err != nil {
		c.host.Logf("switch all: drop %s from the conversations following the defaults: %v", sid, err)
	}
}
