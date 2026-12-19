package inboxview

import (
	"encoding/binary"
	"hash/maphash"
	"maps"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// completed retains projected bytes for one complete response only. Older
// delta bases retain hashes, never a second copy of the whole inbox.
type completed struct {
	shape      Shape
	base, raws [][]byte
	projected  map[string]assistantwire.InboxItemProjection
	items      map[string]rowHash
	whole      uint64
	order      []byte
}

// Projected receives fresh link, task and entity data even on a list cache hit.
func (r *Read) Projected(projected map[string]assistantwire.InboxItemProjection, ok bool) bool {
	r.projected = projected
	return ok
}

func sameProjection(a, b assistantwire.InboxItemProjection) bool {
	return slices.Equal(a.LinkedTasks, b.LinkedTasks) &&
		slices.Equal(a.LinkedPersonalTodos, b.LinkedPersonalTodos) &&
		slices.Equal(a.ExternalEntities, b.ExternalEntities)
}

// sameStorage compares references to live, immutable slices. Neither a map key
// nor a timestamp alone identifies an encoding. Holding both slices prevents
// allocator address reuse, including after removal and reinsertion.
func sameStorage[T any](a, b []T) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

func (k *Snapshots) complete(r *Read, old *Snapshot, shape Shape, ids []string, base [][]byte, now time.Time) (*Snapshot, [][]byte, []string) {
	k.start()
	k.mu.Lock()
	prev := k.latest
	k.mu.Unlock()
	if prev != nil && prev.shape != shape {
		prev = nil
	}
	var p *completed
	if e := r.edit; e != nil && prev != nil && sameStorage(prev.base, e.prior.raws) &&
		maps.EqualFunc(prev.projected, r.projected, sameProjection) {
		p = prev.amend(k.seed, ids, base, e)
		if old != nil && old.whole == prev.whole && len(old.items) == len(prev.items) {
			sn := k.note(p, now, true)
			if old.items[e.id].sum == p.items[e.id].sum {
				return sn, nil, nil
			}
			return sn, p.raws[e.to : e.to+1], nil
		}
	} else {
		p = prepare(k.seed, shape, ids, base, r.projected, prev)
	}
	sn := k.note(p, now, true)
	if old == sn {
		return sn, nil, nil
	}
	if old != nil {
		changed, removed := difference(old.items, sn.items, ids, p.raws)
		return sn, changed, removed
	}
	return sn, p.raws, nil
}

// prepare works outside both locks. The exact same ordered base needs only
// a comparison of the live projections. On membership, order or field changes,
// the previous position by ID lets unchanged rows keep their JSON and hash.
func prepare(seed maphash.Seed, shape Shape, ids []string, base [][]byte, projected map[string]assistantwire.InboxItemProjection, prev *completed) *completed {
	if prev != nil && sameStorage(prev.base, base) && maps.EqualFunc(prev.projected, projected, sameProjection) {
		return prev
	}
	p := &completed{shape: shape, base: base, raws: base, projected: projected, items: make(map[string]rowHash, len(ids))}
	if len(projected) != 0 {
		p.raws = slices.Clone(base)
	}
	p.order = make([]byte, len(ids)*entrySize)
	for i, id := range ids {
		p.record(seed, prev, id, i)
	}
	p.whole = maphash.Bytes(seed, p.order)
	return p
}

// A dense sequence of fixed-size (ID hash, row hash) pairs preserves order.
// Moving one row needs only a copy of the intervening bytes and position edits.
const entrySize = 16

func (p *completed) record(seed maphash.Seed, prev *completed, id string, i int) {
	row := p.finish(seed, prev, id, i)
	p.items[id] = row
	pos := p.order[i*entrySize:]
	binary.LittleEndian.PutUint64(pos, maphash.String(seed, id))
	binary.LittleEndian.PutUint64(pos[8:], row.sum)
}

func (prev *completed) amend(seed maphash.Seed, ids []string, base [][]byte, e *edit) *completed {
	p := &completed{shape: prev.shape, base: base, raws: base, projected: prev.projected,
		items: maps.Clone(prev.items), order: slices.Clone(prev.order)}
	if len(prev.projected) != 0 {
		p.raws = move(prev.raws, e, base[e.to])
	}
	from, to := e.from*entrySize, e.to*entrySize
	if from < to {
		copy(p.order[from:to], prev.order[from+entrySize:to+entrySize])
	} else if to < from {
		copy(p.order[to+entrySize:from+entrySize], prev.order[to:from])
	}
	for i := min(e.from, e.to); i <= max(e.from, e.to); i++ {
		id := ids[i]
		p.items[id] = rowHash{prev.items[id].sum, i}
	}
	p.record(seed, prev, e.id, e.to)
	p.whole = maphash.Bytes(seed, p.order)
	return p
}

func (p *completed) finish(seed maphash.Seed, prev *completed, id string, i int) rowHash {
	projection := p.projected[id]
	if prev != nil {
		if row, ok := prev.items[id]; ok && sameStorage(prev.base[row.index], p.base[i]) && sameProjection(prev.projected[id], projection) {
			if !empty(projection) {
				p.raws[i] = prev.raws[row.index]
			}
			return rowHash{row.sum, i}
		}
	}
	if !empty(projection) {
		p.raws[i] = appendFields(p.base[i], projection)
	}
	return rowHash{maphash.Bytes(seed, p.raws[i]), i}
}
