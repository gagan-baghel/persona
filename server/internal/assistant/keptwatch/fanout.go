package keptwatch

import (
	"fmt"
	"math"
	"slices"
	"sync"
	"time"
)

// The per-sender wake cap of conversation_send (a sender that fans the same round out to many conversations must
// not wake them all). A sender that wakes Wide or more conversations within
// Window has the ones past that kept for their receivers with a deferred wake (#14352) that goes to the back of the
// sender's queue and still counts against the cap, so a broadcast spreads out over time. Woken holds whom each sender
// woke lately; NextSlot is when a deferred wake may go.
const Wide = 3

// Window is the rolling window of the cap. A variable so tests can shorten it.
var Window = 10 * time.Minute

// Woken is, per sender, when it last woke each conversation by conversation_send. The zero Woken is ready. Its lock is
// a leaf: no method calls out while holding it.
type Woken struct {
	mu    sync.Mutex
	woken map[string]map[string]time.Time
}

// Admit says whether sender may wake target at now: yes when target is one it woke within the window, or when the
// conversations it woke within the window, with target, are fewer than Wide. A yes is recorded.
func (f *Woken) Admit(sender, target string, now time.Time) bool {
	ok, _, _, _ := f.AdmitReturningPrev(sender, target, now)
	return ok
}

// AdmitReturningPrev is Admit plus the prior recorded time (for rollback on a failed save) and, when refused, the
// earliest time sender's window has room for another distinct target.
func (f *Woken) AdmitReturningPrev(sender, target string, now time.Time) (admitted bool, prev time.Time, hadPrev bool, nextAt time.Time) {
	now = now.UTC()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.woken == nil {
		f.woken = map[string]map[string]time.Time{}
	}
	seen := f.woken[sender]
	for id, at := range seen {
		if now.Sub(at) >= Window {
			delete(seen, id)
		}
	}
	if old, again := seen[target]; again {
		seen[target] = now
		return true, old, true, time.Time{}
	}
	if len(seen)+1 >= Wide {
		return false, time.Time{}, false, EarliestSlot(seen, now, now)
	}
	if seen == nil {
		seen = map[string]time.Time{}
		f.woken[sender] = seen
	}
	seen[target] = now
	return true, time.Time{}, false, time.Time{}
}

// Restore undoes an admission recorded at at if no newer admission replaced it.
func (f *Woken) Restore(sender, target string, prev time.Time, hadPrev bool, at time.Time) {
	at = at.UTC()
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := f.woken[sender]
	if cur, ok := seen[target]; !ok || !cur.Equal(at) {
		return
	}
	if hadPrev {
		seen[target] = prev
	} else {
		delete(seen, target)
		if len(seen) == 0 {
			delete(f.woken, sender)
		}
	}
}

// SenderWindow is a copy of sender's wake times within Window at now.
func (f *Woken) SenderWindow(sender string, now time.Time) map[string]time.Time {
	now = now.UTC()
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := f.woken[sender]
	if len(seen) == 0 {
		return nil
	}
	out := make(map[string]time.Time, len(seen))
	for id, at := range seen {
		if now.Sub(at) < Window {
			out[id] = at
		}
	}
	return out
}

// Snapshot is a deep copy of every wake time within Window at now, for the durable relay state.
func (f *Woken) Snapshot(now time.Time) map[string]map[string]time.Time {
	now = now.UTC()
	f.mu.Lock()
	defer f.mu.Unlock()
	var out map[string]map[string]time.Time
	for sender, seen := range f.woken {
		for id, at := range seen {
			if now.Sub(at) >= Window {
				delete(seen, id)
				continue
			}
			if out == nil {
				out = map[string]map[string]time.Time{}
			}
			if out[sender] == nil {
				out[sender] = map[string]time.Time{}
			}
			out[sender][id] = at
		}
		if len(seen) == 0 {
			delete(f.woken, sender)
		}
	}
	return out
}

// Merge takes in saved wake times within Window at now, keeping whichever time is newer.
func (f *Woken) Merge(saved map[string]map[string]time.Time, now time.Time) {
	if len(saved) == 0 {
		return
	}
	now = now.UTC()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.woken == nil {
		f.woken = map[string]map[string]time.Time{}
	}
	for sender, seen := range saved {
		for id, at := range seen {
			at = at.UTC()
			if now.Sub(at) >= Window {
				continue
			}
			cur := f.woken[sender]
			if cur == nil {
				cur = map[string]time.Time{}
				f.woken[sender] = cur
			}
			if prev, ok := cur[id]; !ok || at.After(prev) {
				cur[id] = at
			}
		}
	}
}

// EarliestSlot is the earliest time >= max(start, now) when fewer than Wide-1 entries in active remain within Window.
func EarliestSlot(active map[string]time.Time, start, now time.Time) time.Time {
	if start.Before(now) {
		start = now
	}
	capLimit := Wide - 1
	if capLimit <= 0 {
		return start.Add(Window)
	}
	var ts []time.Time
	for _, at := range active {
		if start.Sub(at) < Window {
			ts = append(ts, at)
		}
	}
	if len(ts) < capLimit {
		return start
	}
	slices.SortFunc(ts, time.Time.Compare)
	t := ts[len(ts)-capLimit].Add(Window)
	if t.Before(start) {
		return start
	}
	return t
}

// Queued is one of a sender's pending deferred wakes: its id, target and time, and whether a delivery claimed it.
type Queued struct {
	id, target string
	at         time.Time
	claimed    bool
	// notBefore is non-zero for a caller wake_by deadline wait; zero for a fanout-cap queue slot. A far-future
	// deadline must not order immediate cap slots behind it (NextSlot isolates the two kinds).
	notBefore time.Time
}

// NewQueued is the deferred wake id of target at at; claimed: a delivery is waking it now.
func NewQueued(id, target string, at time.Time, claimed bool) Queued {
	return Queued{id: id, target: target, at: at, claimed: claimed}
}

// NewDeadlineQueued is a Queued backed by a caller wake_by deadline (notBefore equals the deadline).
func NewDeadlineQueued(id, target string, at, notBefore time.Time, claimed bool) Queued {
	return Queued{id: id, target: target, at: at, claimed: claimed, notBefore: notBefore}
}

// NextSlot is the earliest time >= now (and at or after every counted deferred wake of the sender, queued, so a new
// wake goes to the back of the queue) when the sender's window has room for another distinct target, given whom it
// woke (actual). excludeID leaves out a wait that is itself being rescheduled; when beforeAt is non-zero, only waits
// ahead of (beforeAt, excludeID) count, so a slight timer jitter never pushes an earlier wait behind a later wave.
func NextSlot(actual map[string]time.Time, queued []Queued, excludeID string, beforeAt, now time.Time) time.Time {
	now = now.UTC()
	var ahead []Queued
	for _, q := range queued {
		if q.id == excludeID {
			continue
		}
		// A caller wake_by deadline more than one window away belongs to the deadline queue, not the burst-cap
		// ordering: it must never push a normal fanout slot (or a deadline due within the window) hours later.
		if !q.notBefore.IsZero() && q.notBefore.After(now.Add(Window)) {
			continue
		}
		if !beforeAt.IsZero() && (q.at.After(beforeAt) || (q.at.Equal(beforeAt) && q.id > excludeID)) {
			continue
		}
		// A claimed wait whose target is already recorded in actual has already taken its slot.
		if _, inActual := actual[q.target]; q.claimed && inActual {
			continue
		}
		q.at = q.at.UTC()
		ahead = append(ahead, q)
	}
	slices.SortStableFunc(ahead, func(a, b Queued) int { return a.at.Compare(b.at) })
	active := make(map[string]time.Time, len(actual)+len(ahead))
	for id, at := range actual {
		if now.Sub(at) < Window {
			active[id] = at.UTC()
		}
	}
	start := now
	for _, q := range ahead {
		at := q.at
		if at.Before(start) {
			at = start
		}
		t := EarliestSlot(active, at, now)
		for id, seenAt := range active {
			if t.Sub(seenAt) >= Window {
				delete(active, id)
			}
		}
		active[q.target] = t
		start = t
	}
	return EarliestSlot(active, start, now)
}

// KeptAnswer is conversation_send's answer when the cap kept a message meant to wake name, now with kept messages
// waiting there, to be woken in about wait.
func KeptAnswer(name string, kept int, wait time.Duration) string {
	mins := max(1, int(math.Ceil(wait.Minutes())))
	unit := "minutes"
	if mins == 1 {
		unit = "minute"
	}
	winMins := max(1, int(math.Ceil(Window.Minutes())))
	return fmt.Sprintf("Kept for %q (%d kept there); it will be woken automatically in about %d %s (or sooner if another message wakes it first) — no need to send it again. "+
		// i18n-ignore: a tool answer to the model; the Chinese mirrors the English rulebook wording.
		"This conversation reached its wake cap (%d conversations in %d minutes); a rule for every leader belongs in the shared rulebook (规矩请写进共享规则册), not in a message to each; "+
		"to wake it immediately, quote the owner's request.",
		name, kept, mins, unit, Wide-1, winMins)
}
