package inboxview

import (
	"maps"
	"slices"
	"sort"
	"time"
)

type edit struct {
	prior    *listing
	id       string
	from, to int
}

// SingleEdit restricts collection to one previously visible, still visible
// open row outside cross-source deduplication. Otherwise the ordinary pass
// recomputes membership, cut, folds and duplicate links. Called under the
// inbox lock. All unchanged rows remain in order when the edited row is skipped.
func SingleEdit[T any](r *Read, items map[string]*T, visible func(*T) (string, bool), at func(*T) time.Time) map[string]*T {
	if r == nil || r.edit == nil {
		return nil
	}
	e := r.edit
	r.edit = nil
	it := items[e.id]
	if it == nil {
		return nil
	}
	if source, ok := visible(it); !ok || source != e.prior.editable[e.id] {
		return nil
	}
	e.from = slices.Index(e.prior.ids, e.id)
	if e.from < 0 {
		return nil
	}
	e.to = sort.Search(len(e.prior.ids)-1, func(i int) bool {
		if i >= e.from {
			i++
		}
		id := e.prior.ids[i]
		return CompareListRows(at(items[id]), id, at(it), e.id) >= 0
	})
	r.edit = e
	return map[string]*T{e.id: it}
}

func move[T any](in []T, e *edit, value T) []T {
	out := slices.Clone(in)
	if e.from < e.to {
		copy(out[e.from:e.to], in[e.from+1:e.to+1])
	} else if e.to < e.from {
		copy(out[e.to+1:e.from+1], in[e.to:e.from])
	}
	out[e.to] = value
	return out
}

// Splice forms a new immutable list after encoding. A same-source open edit
// cannot change source presence, the done cutoff or the set eligible for edits.
func (r *Read) Splice(ids []string, raws [][]byte, hints *Hints) ([]string, [][]byte) {
	if r == nil || r.edit == nil {
		return ids, raws
	}
	e := r.edit
	p := e.prior
	r.building.nextDone, r.building.sources, r.building.editable = p.nextDone, p.sources, p.editable
	_, had := p.hints[e.id]
	if had || len(*hints) != 0 {
		all := maps.Clone(p.hints)
		if all == nil {
			all = make(Hints)
		}
		delete(all, e.id)
		maps.Copy(all, *hints)
		*hints = all
	} else {
		*hints = p.hints
	}
	ids = p.ids
	if e.from != e.to {
		ids = move(ids, e, e.id)
	}
	return ids, move(p.raws, e, raws[0])
}
