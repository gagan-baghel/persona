package sessioncache

import (
	"sync"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
)

// keptRow is a session's row as last encoded from the manager's list (Machine.rows): what the session's bytes in
// that list (raw), its rev and its manager give. A session decoded from the same bytes is the same session, and
// sessions.revs changes only its rev, so while all three are the same the row is too, and so is what projection
// makes of it (asIs).
type keptRow struct {
	raw   string
	rev   int64
	owner string
	row   []byte
	list  []byte
	asIs  bool
}

// KeptBook holds a machine's last encoded rows keyed by session id, under its own lock, plus the average encoded
// row length used to size the next whole-list buffer. The hub root's Machine embeds one by value; the book owns
// only encoded bytes and never touches the hub or a store.
type KeptBook struct {
	mu     sync.Mutex
	rows   map[string]keptRow
	rowLen atomic.Int64 // the average length of the rows Encode gave last (RowsSize)
}

// RowsSize is room for n rows of the length Encode's rows had on average last time, and a little more for these
// to differ: a list encoded whole again (no raws) goes into one buffer of about its size, not one sized from its
// first row with a quarter more to spare. 0 (sized from the first row) before any.
func (b *KeptBook) RowsSize(n int) int {
	size := int(b.rowLen.Load()) * n
	if size == 0 {
		return 0
	}
	return size + size/16 + 1<<10
}

// noteRows keeps the average length of out's rows, for the next list encoded whole to be sized from (RowsSize).
func (b *KeptBook) noteRows(out []SentRow) {
	if len(out) == 0 {
		return
	}
	size := 0
	for _, s := range out {
		size += len(s.Raw)
	}
	b.rowLen.Store(int64(size / len(out)))
}

// Encode is EncodeStamped of list, the kept list or what shown left of it, with raws, what each of its sessions
// came in (Machine.rawsFor; nil: EncodeStamped itself). A session whose bytes, rev and manager are those of its
// last row is that row again, the same slice, so comparing it with what an app has (Delta, SameRows) finds them
// equal at once; only the others are encoded, each into a slice of its own, so that a row kept for long does not
// hold the rest of a list's buffer.
func (b *KeptBook) Encode(list []proto.Session, owner string, raws map[string]string) []SentRow {
	if raws == nil {
		out := EncodeRows(list, true, owner, b.RowsSize(len(list)))
		b.noteRows(out)
		return out
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rows == nil {
		b.rows = make(map[string]keptRow, len(list))
	}
	out := make([]SentRow, 0, len(list))
	var w rowWriter // each row written here, then copied out at its size
	for i := range list {
		s := &list[i]
		raw := raws[s.SessionID] // "" for one listed twice: encoded every time
		last, had := b.rows[s.SessionID]
		if raw != "" && had && last.raw == raw && last.rev == s.Rev && last.owner == owner {
			sent := SentRowOf(s, last.row)
			sent.AsIs, sent.List = last.asIs, last.list
			out = append(out, sent)
			continue
		}
		w.b = w.b[:0]
		sp := w.add(s, true, owner, 0)
		if sp.start < 0 {
			continue // it does not encode: left out
		}
		row := append(make([]byte, 0, sp.end-sp.start), w.row(sp)...)
		sent := SentRowOf(s, row)
		sent.AsIs = !compat.Projects(row) // most rows say "persona" (started_by_persona), few have a name it renames
		sent.List = ListRow(s, true, owner)
		if raw != "" {
			b.rows[s.SessionID] = keptRow{raw: raw, rev: s.Rev, owner: owner, row: row, list: sent.List, asIs: sent.AsIs}
		}
		out = append(out, sent)
	}
	b.noteRows(out)
	if len(b.rows) > len(raws)+len(raws)/4+8 { // sessions the lists no longer name: their rows go
		for id := range b.rows {
			if _, listed := raws[id]; !listed {
				delete(b.rows, id)
			}
		}
	}
	return out
}
