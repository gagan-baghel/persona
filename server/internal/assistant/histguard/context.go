package histguard

import "context"

type liveReadKey struct{}

// WithLiveRead asks durable history reads to bypass the database cache and read the live source directly.
func WithLiveRead(ctx context.Context) context.Context {
	return context.WithValue(ctx, liveReadKey{}, true)
}

// WithoutLiveRead restores durable history caching for child reads (such as retired frozen logical segments).
func WithoutLiveRead(ctx context.Context) context.Context {
	return context.WithValue(ctx, liveReadKey{}, false)
}

// LiveRead reports whether ctx requests bypassing the durable history cache.
func LiveRead(ctx context.Context) bool {
	v, _ := ctx.Value(liveReadKey{}).(bool)
	return v
}

type frozenSegmentKey struct{}

type frozenSegmentSpec struct {
	history string
	end     int
}

// WithFrozenSegment marks ctx as reading an immutable retired logical segment within [1..end] under history.
func WithFrozenSegment(ctx context.Context, history string, end int) context.Context {
	return context.WithValue(ctx, frozenSegmentKey{}, frozenSegmentSpec{history: history, end: end})
}

// FrozenSegment returns the frozen segment generation and inclusive upper sequence bound carried by ctx.
func FrozenSegment(ctx context.Context) (history string, end int, ok bool) {
	v, ok := ctx.Value(frozenSegmentKey{}).(frozenSegmentSpec)
	return v.history, v.end, ok && v.history != "" && v.end > 0
}

// HasFrozenSegment reports whether ctx carries a frozen-segment read marker (regardless of end).
func HasFrozenSegment(ctx context.Context) bool {
	return ctx.Value(frozenSegmentKey{}) != nil
}

// FrozenCovered reports whether ctx targets a retired frozen segment whose verified generation matches history
// and whose durable coverage spans [0..end].
func FrozenCovered(ctx context.Context, history string, covers func(from, through int) bool) (int, bool) {
	frozenHistory, end, ok := FrozenSegment(ctx)
	if !ok || history != frozenHistory || covers == nil || !covers(0, end) {
		return 0, false
	}
	return end, true
}

// SourceKey in a context marks a read of the source made to synchronize durable history: durable history never answers
// it from the database, and the logical layer does not route it again. The value is true.
type SourceKey struct{}

// LogicalSourceKey in a context marks a call already routed to one physical source of a logical conversation (its
// segment on one computer): the logical layer does not route it again, and durable history keeps the source under its
// own key even where the owner turned durable history off, since the logical conversation reads its segments from it.
// The value is true.
type LogicalSourceKey struct{}

// LogicalHistoryOnlyKey in a context marks a durable history sweep that keeps only the sources of logical
// conversations: durable history is off, and the conversations no logical conversation holds are left alone. The value
// is true.
type LogicalHistoryOnlyKey struct{}

// InlineViewSourceKey in a context marks a read the views component makes of an Antigravity conversation for its
// inline cards: Antigravity can show a completed reply under a provisional ID until its native export catches up, and
// the interim and exported session rows can have the same revision and preview, so durable history does not answer
// the read from the database. The value is true; the logical layer sets it to nil for a retired frozen segment, which
// durable history answers.
type InlineViewSourceKey struct{}

type pageMetaKey struct{}

// WithPageMeta asks the durable history read below ctx to tell record what it found of the page it answers:
// coveragePartial for missing ranges or an end it cannot vouch for, payloadIncomplete for an item whose stored payload
// is cut short. The page's own Partial says either, without saying which. A nested WithPageMeta takes the reads below
// it.
func WithPageMeta(ctx context.Context, record func(coveragePartial, payloadIncomplete bool)) context.Context {
	return context.WithValue(ctx, pageMetaKey{}, record)
}

// RecordPageMeta tells the caller that asked through WithPageMeta what the page a read answers is missing. Without
// one it does nothing.
func RecordPageMeta(ctx context.Context, coveragePartial, payloadIncomplete bool) {
	if record, ok := ctx.Value(pageMetaKey{}).(func(bool, bool)); ok && record != nil {
		record(coveragePartial, payloadIncomplete)
	}
}
