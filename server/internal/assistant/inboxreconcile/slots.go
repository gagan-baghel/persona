package inboxreconcile

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inboxautoagent"
)

// OccupiesSlot counts one conversation even if both representations are present.
// A held note is not an ordinary turn. A separately admitted wake still counts.
func OccupiesSlot(open bool, session string, deferred, looking, wakeSlot bool) bool {
	return open && session != "" && (wakeSlot || !deferred && looking)
}

// Closures tracks a row between its optimistic disappearance and the store's
// decision. All accesses except waiting on the returned signal use the book lock.
type Closures[T comparable] struct {
	pending map[T]*closure
}

type closure struct {
	held     bool
	filed    *time.Time
	resolved chan struct{}
	target   inboxautoagent.HardBrakeTarget
}

// Begin retains at most one slot through overlapping writes for the same row.
func (c *Closures[T]) Begin(item T, held bool) {
	if c.pending == nil {
		c.pending = make(map[T]*closure)
	}
	if c.pending[item] == nil {
		c.pending[item] = &closure{resolved: make(chan struct{})}
	}
	p := c.pending[item]
	p.held = p.held || held
}

func (c *Closures[T]) Stage(item T, target inboxautoagent.HardBrakeTarget) {
	c.Begin(item, false)
	c.pending[item].target = target
}

func (c *Closures[T]) Held(item T) bool {
	return c.pending[item] != nil && c.pending[item].held
}

// Decision is nil when no write owns the row. A start result must not race a rollback.
func (c *Closures[T]) Decision(item T) <-chan struct{} {
	if p := c.pending[item]; p != nil {
		return p.resolved
	}
	return nil
}

func (c *Closures[T]) Finish(item T, committed bool, queue *inboxautoagent.HardBrakeQueue) bool {
	p := c.pending[item]
	if p == nil {
		return false
	}
	delete(c.pending, item)
	close(p.resolved)
	if !committed {
		return false
	}
	if p.target.HasWork() {
		queue.Enqueue(p.target)
	}
	return p.held
}

// OrderWakes joins source notifications and follow-ups on the same row, preserving
// the earlier eligibility time. An item ID breaks ties independently of map order.
type Wake[T comparable] struct {
	item          T
	at            time.Time
	source, check bool
}

func (w Wake[T]) Parts() (T, bool, bool) { return w.item, w.source, w.check }

func OrderWakes[T comparable](items map[string]T, due []T, sourceAt, checkAt func(T) *time.Time, id func(T) string) []Wake[T] {
	byItem := map[T]Wake[T]{}
	for _, it := range items {
		if at := sourceAt(it); at != nil {
			byItem[it] = Wake[T]{item: it, at: *at, source: true}
		}
	}
	for _, it := range due {
		if at := checkAt(it); at != nil {
			w := byItem[it]
			if !w.source || at.Before(w.at) {
				w.at = *at
			}
			w.item, w.check = it, true
			byItem[it] = w
		}
	}
	out := make([]Wake[T], 0, len(byItem))
	for _, w := range byItem {
		out = append(out, w)
	}
	slices.SortFunc(out, func(a, b Wake[T]) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		return cmp.Compare(id(a.item), id(b.item))
	})
	return out
}

// ClassifyTurn distinguishes a live conversation from a stale start reservation.
// A deferred Agent stop does not represent an active processing turn.
func ClassifyTurn(deferred, agent, stopped, hasSession, running, looking, retry bool, started *time.Time, expiry time.Time) (inspect, requeue bool) {
	if deferred && (!agent || stopped) {
		return false, false
	}
	if hasSession && (running || looking || agent) || agent && retry {
		return true, false
	}
	return false, running && !hasSession && (started == nil || started.Before(expiry))
}

// RequestPass coalesces notifications without losing an arrival during unlock.
func RequestPass(ctx context.Context, again *atomic.Bool, handing *sync.Mutex, pass func(context.Context)) {
	again.Store(true)
	if !handing.TryLock() {
		return
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		for {
			for again.Swap(false) {
				pass(ctx)
			}
			handing.Unlock()
			if !again.Load() || !handing.TryLock() {
				return
			}
		}
	}()
}

// RestoreChain removes just the additions made by one failed filing, keeping
// concurrent edits and the newest tail of a capped history.
func RestoreChain[T any](prev, applied, live []T, limit int, id func(T) string) []T {
	old := make(map[string]bool, len(prev))
	for _, e := range prev {
		old[id(e)] = true
	}
	added := map[string]bool{}
	for _, e := range applied {
		if !old[id(e)] {
			added[id(e)] = true
		}
	}
	current := map[string]T{}
	for _, e := range live {
		current[id(e)] = e
	}
	chain := slices.Clone(prev)
	for i, e := range chain {
		if c, ok := current[id(e)]; ok {
			chain[i] = c
		}
	}
	for _, e := range live {
		if !old[id(e)] && !added[id(e)] {
			chain = append(chain, e)
		}
	}
	return chain[max(0, len(chain)-limit):]
}

// CopyRecord detaches the record itself. Callers also clone slices they mutate.
func CopyRecord[T any](src *T) *T {
	if src == nil {
		return nil
	}
	out := *src
	return &out
}

// Filed records the exact successful marker. A subsequent reopen may still fail,
// restoring this marker and leaving the earlier closure responsible for release.
func (c *Closures[T]) Filed(item T, done *time.Time) {
	if p := c.pending[item]; p != nil {
		p.filed = done
	}
}

// Commit resolves exactly the closures captured under the lock before this write.
// A successor filing owns the decision until its own write completes.
func (c *Closures[T]) Commit(decisions map[T]<-chan struct{}, failed map[string]bool, queue *inboxautoagent.HardBrakeQueue,
	status func(T) (id string, pending, closed bool, done *time.Time), isOpen func(string) bool) ([]inboxautoagent.HardBrakeTarget, bool) {
	var committed []string
	released := false
	for item, decision := range decisions {
		id, pending, closed, done := status(item)
		if c.Decision(item) != decision || pending {
			continue
		}
		p := c.pending[item]
		ok := closed && (!failed[id] || done != nil && p.filed == done)
		if c.Finish(item, ok, queue) || p.held && p.filed != nil && !closed {
			released = true
		}
		if ok {
			committed = append(committed, id)
		}
	}
	// The list contains successful operations only. A failed second write can
	// have restored the first write's marker, so its error belongs to that write.
	return inboxautoagent.FlushHardBrakes(queue, committed, func(id string) string { return id }, isOpen, nil, time.Now()), released
}

// OrderedDue includes terminal follow-ups even when they cannot wake a session.
func OrderedDue[T any](items map[string]T, eligible func(T) bool, key func(T) (time.Time, string)) []T {
	var due []T
	for _, it := range items {
		if eligible(it) {
			due = append(due, it)
		}
	}
	slices.SortFunc(due, func(a, b T) int {
		at, aid := key(a)
		bt, bid := key(b)
		if c := at.Compare(bt); c != 0 {
			return c
		}
		return cmp.Compare(aid, bid)
	})
	return due
}
