package inboxview

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// CompareListRows orders rows newest first and breaks ties by ID, so repeated lists have the same order.
func CompareListRows(at1 time.Time, id1 string, at2 time.Time, id2 string) int {
	if c := at2.Compare(at1); c != 0 {
		return c
	}
	return strings.Compare(id1, id2)
}

// WriteList writes the answer using the prepared item and triage JSON. It returns false before writing if as_of
// or stored sources fail to encode.
func WriteList(w http.ResponseWriter, items [][]byte, asOf time.Time, triage json.RawMessage, stored *assistantwire.InboxStoredSources) bool {
	at, err := json.Marshal(asOf)
	if err != nil {
		return false
	}
	var sr []byte
	if stored != nil {
		sr, err = json.Marshal(stored)
		if err != nil {
			return false
		}
	}
	const head, mid, tail = `{"as_of":`, `,"items":[`, `],"triage":`
	extra := 0
	if stored != nil {
		extra = len(`],"stored_sources":`) + len(sr) + len(`,"triage":`) - len(tail)
	}
	n := len(head) + len(at) + len(mid) + max(len(items)-1, 0) + len(tail) + len(triage) + len("}\n") + extra
	for _, raw := range items {
		n += len(raw)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if g, ok := w.(interface{ Grow(int) }); ok { // the bus's recorder (serveHTTP): one buffer of the answer's size
		g.Grow(n)
	}
	put := func(p []byte) { _, _ = w.Write(p) }
	put(append(append([]byte(head), at...), mid...))
	for i, raw := range items {
		if i > 0 {
			put(comma)
		}
		put(raw)
	}
	if stored != nil {
		put([]byte(`],"stored_sources":`))
		put(sr)
		put([]byte(`,"triage":`))
	} else {
		put([]byte(tail))
	}
	put(append(triage, '}', '\n'))
	return true
}

var comma = []byte{','}

// difference returns changed items in list order and the sorted IDs that left the list.
func difference(before, current map[string]rowHash, ids []string, raws [][]byte) (changed [][]byte, removed []string) {
	for i, id := range ids {
		if row, ok := before[id]; !ok || row.sum != current[id].sum {
			changed = append(changed, raws[i])
		}
	}
	for id := range before {
		if _, ok := current[id]; !ok {
			removed = append(removed, id)
		}
	}
	slices.Sort(removed)
	return changed, removed
}

// Answer stores the exact delta base only after the row projections have succeeded.
func (r *Read) Answer(w http.ResponseWriter, k *Snapshots, shape Shape, since string, ids []string, raws [][]byte, asOf time.Time, triage json.RawMessage, stored *assistantwire.InboxStoredSources) {
	old := k.Find(since, shape, asOf)
	var now *Snapshot
	var removed []string
	if r.first {
		AppendProjections(raws, ids, r.projected)
		ids, raws = r.Fit(ids, raws)
		now = k.Note(shape, ids, raws, asOf)
	} else {
		now, raws, removed = k.complete(r, old, shape, ids, raws, asOf)
	}
	r.writeSince(w, raws, removed, k.Cursor(now), old != nil, asOf, triage, stored)
}

// writeSince writes a list answered for `since`, its keys ordered as encoding/json orders the response: as_of,
// cursor, delta (a delta only), items, removed (a delta only: {"id"} objects, so the hub stamps their manager as it
// stamps the items'), stored_sources when known, triage.
func (r *Read) writeSince(w http.ResponseWriter, items [][]byte, removed []string, cursor string, delta bool, asOf time.Time, triage json.RawMessage, stored *assistantwire.InboxStoredSources) {
	at, atErr := json.Marshal(asOf)
	cur, _ := json.Marshal(cursor)
	var sr []byte
	var storedErr error
	if stored != nil {
		sr, storedErr = json.Marshal(stored)
	}
	if atErr != nil || storedErr != nil {
		http.Error(w, "inbox: cannot encode the list", http.StatusInternalServerError)
		return
	}
	var b bytes.Buffer
	b.WriteString(`{"as_of":`)
	b.Write(at)
	b.WriteString(`,"cursor":`)
	b.Write(cur)
	if delta {
		b.WriteString(`,"delta":true`)
	}
	b.WriteString(`,"items":[`)
	for i, raw := range items {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(raw)
	}
	b.WriteByte(']')
	if r.partial {
		b.WriteString(`,"partial":true`)
	}
	if delta {
		b.WriteString(`,"removed":[`)
		for i, id := range removed {
			if i > 0 {
				b.WriteByte(',')
			}
			q, _ := json.Marshal(id)
			b.WriteString(`{"id":`)
			b.Write(q)
			b.WriteByte('}')
		}
		b.WriteByte(']')
	}
	if stored != nil {
		b.WriteString(`,"stored_sources":`)
		b.Write(sr)
	}
	b.WriteString(`,"triage":`)
	b.Write(triage)
	b.WriteString("}\n")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	r.timings(w)
	_, _ = w.Write(b.Bytes())
}

// DoneOrder orders done items newest done first, by id (descending) among those of the same moment, as the history
// pages them (inbox_items' done_at DESC, id DESC).
func DoneOrder(at1 *time.Time, id1 string, at2 *time.Time, id2 string) int {
	if c := at2.Compare(*at1); c != 0 {
		return c
	}
	return strings.Compare(id2, id1)
}
