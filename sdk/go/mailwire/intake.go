package mailwire

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"iter"
	"slices"
)

// Receipt identifies a message across UIDVALIDITY changes in one folder.
// Keep the exact bytes used by persisted Inbox receipts.
func Receipt(id, from, date, subject, snippet string) string {
	if id != "" {
		return "id:" + id
	}
	return fmt.Sprintf("hash:%x", sha256.Sum256([]byte(from+"\x00"+date+"\x00"+subject+"\x00"+snippet)))
}

// WithoutReplays excludes previous generations of this account and folder.
// Distinct UIDs in the same generation can legitimately share a Message-ID.
func WithoutReplays[M any](page []M, previous map[string]bool, receipt func(M) string) []M {
	if len(previous) == 0 {
		return page
	}
	return slices.DeleteFunc(slices.Clone(page), func(m M) bool { return previous[receipt(m)] })
}

// Threads groups one mailbox page in first-appearance order and yields each
// thread oldest UID first. Both the provider and Inbox use this ordering,
// including when their summary formats differ across a rolling upgrade.
func Threads[M any](page []M, thread func(M) string, uid func(M) uint32) iter.Seq2[string, []M] {
	return func(yield func(string, []M) bool) {
		groups := make(map[string][]M)
		var order []string
		seen := make(map[uint32]bool)
		for _, m := range page {
			id := uid(m)
			if seen[id] {
				continue
			}
			seen[id] = true
			key := thread(m)
			if _, ok := groups[key]; !ok {
				order = append(order, key)
			}
			groups[key] = append(groups[key], m)
		}
		for _, key := range order {
			list := groups[key]
			slices.SortFunc(list, func(a, b M) int { return cmp.Compare(uid(a), uid(b)) })
			if !yield(key, list) {
				return
			}
		}
	}
}
