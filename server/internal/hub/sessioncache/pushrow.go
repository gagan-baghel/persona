package sessioncache

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/sessionlist"
)

// SentRow is one session of a list, as sent. The struct stays unexported so the
// library's exported-field-record ratchet is unchanged; SentRow is the exported
// alias adapters name. Its fields are exported so the hub root and its white-box
// tests read the encoded bytes and projection flags directly.
type sentRow struct {
	ID     string
	Status string
	// History: a Codex session known only from its rollout (codex_history). Not pushed to a delta app unless it has the
	// session already (a live one that ended): the app fetches the history when it wants it (GET /api/v1/sessions).
	History bool
	// AsIs: compat.ProjectJSON is known to leave raw as it is for an older app (worked out once per row, EncodeKept);
	// false is not known. A whole list whose rows are all asIs goes to older apps without projecting it (Broadcast).
	AsIs bool
	Raw  json.RawMessage
	// List is the row as a whole list or a delta carries it, when that differs from Raw: without background_ended,
	// which only full session info carries (docs/protocol/protocol.md). nil: Raw itself.
	List []byte
}

// SentRow is the exported name the hub root uses for the encoded row shape.
type SentRow = sentRow

// Listed returns the row as a whole list or a delta carries it.
func (s SentRow) Listed() []byte {
	if s.List != nil {
		return s.List
	}
	return s.Raw
}

// ListRow is s's row for a whole list or a delta when it differs from its full row (SentRow.List): a session with
// ended background tasks, as stamped with manager when stamp. Those outcomes were a third of one computer's whole
// list (up to 31 KB a row: 20 outcomes, each with its description and command), and no list view reads them: the
// apps fetch a session's full info for its background panel. nil when the row is the full one.
func ListRow(s *proto.Session, stamp bool, manager string) []byte {
	if len(s.BackgroundEnded()) == 0 {
		return nil
	}
	cp := *s
	cp.SetBackgroundEnded(nil)
	var w rowWriter
	sp := w.add(&cp, stamp, manager, 0)
	if sp.start < 0 {
		return nil
	}
	return w.row(sp)
}

// EncodeSessions encodes each session of list (the same bytes json.Marshal gives) into one buffer, each raw a slice
// of it: one allocation for the list rather than a copy of every session and then a clone of its bytes, what a push
// spent most of its memory on. The raws share the buffer and are only read from then on.
func EncodeSessions(list []proto.Session) []SentRow { return EncodeRows(list, false, "", 0) }

// EncodeStamped is EncodeSessions of list as stamped with manager (stamped), without the copy of the list: a session
// that names another manager is copied alone, into one scratch session, to be encoded.
func EncodeStamped(list []proto.Session, manager string) []SentRow {
	return EncodeRows(list, true, manager, 0)
}

// EncodeRows writes the rows into one buffer of size bytes, or (0) one sized from the first row.
func EncodeRows(list []proto.Session, stamp bool, manager string, size int) []SentRow {
	var w rowWriter
	if size > 0 {
		w.b = make([]byte, 0, size)
	}
	spans := make([]rowSpan, len(list))
	for i := range list {
		more := len(list) - i - 1
		if size > 0 {
			more = 0 // sized already
		}
		spans[i] = w.add(&list[i], stamp, manager, more)
	}
	out := make([]SentRow, 0, len(list))
	for i, sp := range spans {
		if sp.start < 0 {
			continue // it does not encode: left out
		}
		sent := SentRowOf(&list[i], w.row(sp))
		sent.List = ListRow(&list[i], stamp, manager)
		out = append(out, sent)
	}
	return out
}

// SentRowOf is session s sent as row.
func SentRowOf(s *proto.Session, row []byte) SentRow {
	return SentRow{ID: s.SessionID, Status: s.Status, History: s.SourceKind == "codex_history", Raw: row}
}

// rowWriter writes sessions as rows into one buffer: each what json.Marshal gives for it, written by
// proto.AppendSession straight into the buffer, or by encoding/json for a session it leaves to it. json.Encoder,
// which wrote them before, checked and copied again each session's bytes (most of what a row cost).
type rowWriter struct {
	b       []byte
	scratch *proto.Session
}

// rowSpan is where add wrote a row in the buffer; start is -1 for a session that does not encode.
type rowSpan struct{ start, end int }

// add writes s, stamped with manager when stamp (stamp, without changing s), and says where; more is how many
// rows are still to come, for the buffer to be sized from the first.
func (w *rowWriter) add(s *proto.Session, stamp bool, manager string, more int) rowSpan {
	if stamp && s.Manager != manager {
		if w.scratch == nil {
			w.scratch = new(proto.Session)
		}
		*w.scratch = *s
		w.scratch.Manager, s = manager, w.scratch
	}
	start := len(w.b)
	if w.b == nil {
		w.b = make([]byte, 0, 2<<10) // most sessions fit, so the first is not written in growing steps
	}
	b, ok := proto.AppendSession(w.b, s)
	if !ok {
		raw, err := json.Marshal(s) // escapes HTML, as the hub's json.Encoder did
		if err != nil {
			w.b = b[:start]
			return rowSpan{-1, -1}
		}
		b = append(b[:start], raw...)
	}
	w.b = b
	if start == 0 && more > 0 {
		// Sized from the first session, room for the rest to differ a little, so the buffer is rarely regrown.
		w.b = slices.Grow(w.b, len(w.b)*more*5/4)
	}
	return rowSpan{start, len(w.b)}
}

// row is the row at sp, once every row is written (the buffer may move while they are): it has no room to grow
// into the next one.
func (w *rowWriter) row(sp rowSpan) []byte { return w.b[sp.start:sp.end:sp.end] }

// SessionsMessage is the whole-list message (the same bytes as marshalling the sessions themselves). Put together
// from the encoded sessions rather than marshalled: json.Marshal checks and copies every json.RawMessage again,
// half of what a list push cost, for sessions it has just encoded.
func SessionsMessage(machine string, list []SentRow) []byte {
	return sessionlist.SessionsMessage(machine, len(list), func(i int) []byte { return list[i].Listed() })
}

// ForDelta is what a delta app gets of list, given what it has.
func ForDelta(list []SentRow, have map[string][]byte) []SentRow {
	out := make([]SentRow, 0, len(list))
	for _, s := range list {
		if _, had := have[s.ID]; s.History && !had {
			continue
		}
		out = append(out, s)
	}
	return out
}

// Delta is the message taking an app from have to list (nil: nothing changed), and what it then has. Run for
// every delta app on every push, and most pushes change nothing for a given app's machine list, so that case is
// checked first without allocating and gives back have itself. A list naming a session twice, which no node sends,
// may then hide that one of have's sessions went; the next change removes it.
func Delta(machine string, list []SentRow, have map[string][]byte) ([]byte, map[string][]byte) {
	if Unchanged(list, have) {
		return nil, have
	}
	next := make(map[string][]byte, len(list))
	var upsert []json.RawMessage
	for _, s := range list {
		old, had := have[s.ID]
		if s.History && !had {
			continue
		}
		row := s.Listed()
		next[s.ID] = row
		if !had || !bytes.Equal(old, row) {
			upsert = append(upsert, row)
		}
	}
	var remove []string
	for id := range have {
		if _, ok := next[id]; !ok {
			remove = append(remove, id)
		}
	}
	if len(upsert) == 0 && len(remove) == 0 {
		return nil, next
	}
	slices.Sort(remove)
	return sessionlist.DeltaMessage(machine, upsert, remove), next
}

// Unchanged: an app with have needs nothing for list (what ForDelta shows of it is have, byte for byte).
func Unchanged(list []SentRow, have map[string][]byte) bool {
	n := 0
	for _, s := range list {
		old, had := have[s.ID]
		if s.History && !had {
			continue
		}
		if !had || !bytes.Equal(old, s.Listed()) {
			return false
		}
		n++
	}
	return n == len(have)
}

// SameRows: a and b are the same list, session for session in the same order (what the apps read of it).
func SameRows(a, b []SentRow) bool {
	return slices.EqualFunc(a, b, func(x, y SentRow) bool { return x.ID == y.ID && bytes.Equal(x.Raw, y.Raw) })
}

// AllAsIs: compat.ProjectJSON is known to leave every row of list as it is.
func AllAsIs(list []SentRow) bool {
	for _, s := range list {
		if !s.AsIs {
			return false
		}
	}
	return true
}

// ProjectsJSON projects a whole/delta message for an older app through the compatibility projection.
func ProjectsJSON(raw []byte, canonical bool) []byte { return compat.ProjectJSON(raw, canonical) }
