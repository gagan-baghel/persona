package memoryapp

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// The bounds of one MemoryEntry, as memory.schema.json states them. They are
// exported so the assistant root package's wire tests pin the same limits.
const (
	EntryTextMost       = 4096
	EntryCategoriesMost = 8
	EntrySubjectsMost   = 16
	EntrySubjectMost    = 80
	EntryRankMost       = 1000
)

// NormalizeSubjects maps an entry's subjects to assembler tags: whitespace
// collapsed, empty and over-long values dropped, duplicates dropped, at most
// EntrySubjectsMost in the extension's own order.
func NormalizeSubjects(subjects []string) []string {
	var tags []string
	for _, s := range subjects {
		s = strings.Join(strings.Fields(s), " ")
		if s == "" || utf8.RuneCountInString(s) > EntrySubjectMost || slices.Contains(tags, s) {
			continue
		}
		if tags = append(tags, s); len(tags) == EntrySubjectsMost {
			break
		}
	}
	return tags
}

// StandingBudget applies the extension's stated standing bytes (#15312): an
// invalid owner choice falls back to fallback; no stated amount means the
// owner choice, otherwise it is capped at the larger of that choice and floor.
func StandingBudget(stated, owner, fallback, floor int, allowed []int) int {
	if !slices.Contains(allowed, owner) {
		owner = fallback
	}
	if stated <= 0 {
		return owner
	}
	return min(stated, max(owner, floor))
}
