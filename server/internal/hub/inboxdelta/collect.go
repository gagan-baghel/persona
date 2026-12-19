package inboxdelta

import "github.com/nwverse/persona/server/internal/assistantwire"

// Collect asks each manager with its own cursor in roster order. Nil heads
// mean a failure, so the caller can still fall back before writing anything.
// If any manager lost its base, replace the other managers' deltas with full
// reads. The caller keeps the latest body for each index.
func Collect(ids []string, held map[string]string, ask func(i int, since string) (assistantwire.InboxSinceHead, bool)) ([]assistantwire.InboxSinceHead, bool) {
	heads := make([]assistantwire.InboxSinceHead, len(ids))
	delta := true
	for i, id := range ids {
		head, ok := ask(i, held[id])
		if !ok {
			return nil, false
		}
		heads[i] = head
		delta = delta && head.Delta
	}
	if !delta {
		for i, head := range heads {
			if head.Delta {
				full, ok := ask(i, "")
				if !ok {
					return nil, false
				}
				heads[i] = full
			}
		}
	}
	return heads, delta
}
