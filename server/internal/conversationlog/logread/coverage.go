package logread

import (
	"github.com/nwverse/persona/server/internal/conversationlog"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
)

// MergeRanges adds one source span without modifying the stored coverage.
func MergeRanges(ranges []logwire.Range, add logwire.Range) []logwire.Range {
	spans := make([]conversationlog.Range, 0, len(ranges)+1)
	for _, r := range ranges {
		spans = append(spans, conversationlog.NewRange(r.From, r.Through))
	}
	merged := conversationlog.NewRange(add.From, add.Through).MergeInto(spans)
	out := make([]logwire.Range, len(merged))
	for i, r := range merged {
		out[i] = logwire.Range(r)
	}
	return out
}

// Covers checks for a single uninterrupted span in the stored coverage.
func Covers(ranges []logwire.Range, from, through int) bool {
	for _, r := range ranges {
		if conversationlog.NewRange(r.From, r.Through).Covers(from, through) {
			return true
		}
	}
	return false
}
