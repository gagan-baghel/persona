package conversationlog

import "math"

// Logical cursors must also fit clients whose sequence type is a signed int32.
const MaxLogicalSeq = math.MaxInt32 - 1

// Seq maps a physical position to a logical cursor if it fits on every client.
func Seq(offset, source int) (int, bool) {
	if source < 0 || offset < 0 || offset > MaxLogicalSeq || source > MaxLogicalSeq-offset {
		return 0, false
	}
	return offset + source, true
}

// Span includes an empty bridge at a segment boundary. Never advance over a gap
// within a physical source, nor beyond a retired source's frozen line end.
// A source answers a cursor past its end with from > through: the cursor is from
// an earlier numbering of the source (agy renumbers a turn's live steps when its
// export replaces them, under a new history). That is the empty span at the
// source's end. The batch must still reach its reader: its new history is what
// tells the reader to start over, and refusing it would leave the reader on a
// cursor the source may not reach again for many turns.
func (r Range) Span(frozenEnd *int) Range {
	r.From = min(r.From, r.Through)
	if frozenEnd != nil {
		r.From, r.Through = min(r.From, *frozenEnd), min(r.Through, *frozenEnd)
	}
	return r
}
