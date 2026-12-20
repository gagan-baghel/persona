package inboxview

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Current holds at most one complete, unprojected list under the inbox lock.
// Observers keep immutable slices after releasing that lock. A concurrent edit
// prevents an earlier reader from installing its list when encoding finishes.
type Current struct {
	version uint64
	list    *listing
	dirty   string
}

type listing struct {
	version          uint64
	count            int
	shape            Shape
	cutoff, nextDone time.Time
	sources          assistantwire.InboxStoredSources
	ids              []string
	raws             [][]byte
	hints            Hints
	editable         map[string]string
}

// Coalesce all invalidations of the same item (including save and rollback).
// More than one distinct change discards the base and uses the ordinary listing.
func (c *Current) Invalidate(id string) {
	c.version++
	if c.list != nil && id != "" && (c.dirty == "" || c.dirty == id) {
		if _, ok := c.list.editable[id]; ok {
			c.dirty = id
			return
		}
	}
	c.list, c.dirty = nil, ""
}

// Lookup excludes previews: selection and byte limiting may compact the slices.
// A completed row remains visible exactly at its cutoff, then ages out. Moving
// the clock backwards can bring a previously invisible row back.
func (c *Current) Lookup(r *Read, shape Shape, count int, cutoff time.Time, hints *Hints) ([][]byte, []string, bool) {
	if r == nil || r.first {
		return nil, nil, false
	}
	if p := c.list; p != nil && p.count == count && p.shape == shape && !cutoff.Before(p.cutoff) &&
		(p.nextDone.IsZero() || !cutoff.After(p.nextDone)) {
		if c.dirty == "" {
			*hints = p.hints
			return p.raws, p.ids, true
		}
		r.edit = &edit{prior: p, id: c.dirty}
	}
	r.building = &listing{version: c.version, count: count, shape: shape, cutoff: cutoff}
	return nil, nil, false
}

// Observe includes filtered rows: a done row can affect the cut, a hidden
// duplicate can affect another row, and source presence spans the entire book.
func (r *Read) Observe(id, source string, done *time.Time) {
	if r == nil || r.building == nil || r.edit != nil {
		return
	}
	p := r.building
	IncludeSource(&p.sources, source)
	if done == nil && source != "larkcli" && source != "larkx" {
		if p.editable == nil {
			p.editable = make(map[string]string, p.count)
		}
		p.editable[id] = source
	}
	if done != nil && !done.Before(p.cutoff) && (p.nextDone.IsZero() || done.Before(p.nextDone)) {
		p.nextDone = *done
	}
}

func (c *Current) Publish(r *Read, ids []string, raws [][]byte, hints *Hints) {
	if r == nil || r.building == nil {
		return
	}
	p := r.building
	r.building = nil
	if p.version == c.version {
		p.ids, p.raws, p.hints = ids, raws, *hints
		c.list, c.dirty = p, ""
	}
}

func IncludeSource(out *assistantwire.InboxStoredSources, source string) {
	switch source {
	case "lark", "larkcli":
		out.Lark = true
	case "mail":
		out.Mail = true
	}
}

// Sources returns in-memory presence only. The database may retain other history.
func (c *Current) Sources(count int) (assistantwire.InboxStoredSources, bool) {
	if p := c.list; p != nil && c.dirty == "" && p.count == count {
		return p.sources, true
	}
	return assistantwire.InboxStoredSources{}, false
}
