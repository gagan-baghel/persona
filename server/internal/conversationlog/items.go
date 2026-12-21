// Package conversationlog defines source coverage, logical cursors and item normalization rules.
//
//persona:layer core
package conversationlog

import (
	"sort"
	"unicode/utf8"
)

// Range covers source positions after From through Through. The zero Range is an empty history at position zero.
type Range struct {
	From, Through int
}

// NewRange describes one source span, including positions without normalized items.
func NewRange(from, through int) Range {
	return Range{From: from, Through: through}
}

// Covers reports whether the entire requested span lies in this range.
func (r Range) Covers(from, through int) bool {
	return r.From <= from && r.Through >= through
}

// MergeInto adds r and coalesces overlapping and adjacent spans in place. Gaps stay uncovered.
func (r Range) MergeInto(ranges []Range) []Range {
	ranges = append(ranges, r)
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].From < ranges[j].From })
	merged := ranges[:0]
	for _, r := range ranges {
		if r.From < 0 || r.Through < r.From {
			continue
		}
		if len(merged) > 0 && r.From <= merged[len(merged)-1].Through {
			merged[len(merged)-1].Through = max(merged[len(merged)-1].Through, r.Through)
		} else {
			merged = append(merged, r)
		}
	}
	return merged
}

// ValidIdentity checks the fields needed to recover a source item.
func ValidIdentity(id string, seq int, role, kind string) bool {
	return id != "" && len(id) <= 512 && seq > 0 && len(role) <= 64 && len(kind) <= 64
}

// Prefix limits a preview to n bytes without splitting a UTF-8 character.
func Prefix(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
