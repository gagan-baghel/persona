package inboxview

import (
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Read belongs to one list request. Only a cold, unfiltered request can opt in
// to a subset. Its cursor names exactly the rows sent, so a normal delta can
// finish the list even if items change between requests.
type Read struct {
	edit                                *edit
	building                            *listing
	projected                           map[string]assistantwire.InboxItemProjection
	actions                             map[string]bool
	first, partial                      bool
	started, acquired, released, listed time.Time
}

func StartRead(first bool) *Read { return &Read{first: first, started: time.Now()} }
func (r *Read) Acquired(now time.Time) {
	if r != nil {
		r.acquired = now
	}
}
func (r *Read) Released() {
	if r != nil {
		r.released = time.Now()
	}
}
func (r *Read) Listed() { r.listed = time.Now() }

type candidate struct {
	id     string
	at     time.Time
	action bool
}

func compareCandidates(a, b candidate) int {
	if a.action != b.action {
		if a.action {
			return -1
		}
		return 1
	}
	return CompareListRows(a.at, a.id, b.at, b.id)
}

// SelectInitial keeps at most 50 candidates while holding the store lock.
// Prioritize Needs you, then retain the normal list order within each group.
// Every caller applies its ordinary visibility predicate before selection.
func SelectInitial[T any](r *Read, items map[string]*T, visible func(*T) bool, rank func(*T) (time.Time, bool)) map[string]*T {
	const limit = 50
	if r == nil || !r.first {
		return items
	}
	var best [limit]candidate
	rows := best[:0]
	for id, it := range items {
		if !visible(it) {
			continue
		}
		at, action := rank(it)
		c := candidate{id, at, action}
		if len(rows) == limit {
			r.partial = true
			if compareCandidates(c, rows[limit-1]) >= 0 {
				continue
			}
			rows = rows[:limit-1]
		}
		i, _ := slices.BinarySearchFunc(rows, c, compareCandidates)
		rows = slices.Insert(rows, i, c)
	}
	for _, c := range rows {
		if !c.action {
			break
		}
		if r.actions == nil {
			r.actions = make(map[string]bool)
		}
		r.actions[c.id] = true
	}
	if !r.partial {
		return items
	}
	selected := make(map[string]*T, len(rows))
	for _, c := range rows {
		selected[c.id] = items[c.id]
	}
	return selected
}

// Fit limits unusually large lists without cutting a chain or dropping fields.
// Always make progress, even when one complete item alone exceeds the target.
func (r *Read) Fit(ids []string, raws [][]byte) ([]string, [][]byte) {
	if !r.first {
		return ids, raws
	}
	// Admit actions before other rows even if a newer non-action is large.
	// Compact in the original list order so applying a delta is unchanged.
	const budget = 230_000 // reserve room for the envelope and manager stamps
	keep := make([]bool, len(ids))
	size := 0
	for _, action := range []bool{true, false} {
		for i, id := range ids {
			if r.actions[id] != action {
				continue
			}
			if size > 0 && size+len(raws[i]) > budget {
				r.partial = true
				break
			}
			keep[i] = true
			size += len(raws[i])
		}
	}
	n := 0
	for i, ok := range keep {
		if ok {
			ids[n], raws[n] = ids[i], raws[i]
			n++
		}
	}
	return ids[:n], raws[:n]
}

func (r *Read) timings(w http.ResponseWriter) {
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	w.Header().Set("Server-Timing", fmt.Sprintf("inbox_wait;dur=%.3f, inbox_hold;dur=%.3f, inbox_rows;dur=%.3f, inbox_projection_meta;dur=%.3f",
		ms(r.acquired.Sub(r.started)), ms(r.released.Sub(r.acquired)), ms(r.listed.Sub(r.released)), ms(time.Since(r.listed))))
}
