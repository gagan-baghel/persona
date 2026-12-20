package kb

import (
	"context"
	"slices"
	"time"
)

// BodylessKinds resolves the kinds a bodyless list may read. An empty kind means the default document and meeting
// stubs; events are available when named explicitly.
func BodylessKinds(kind string) ([]string, bool) {
	switch kind {
	case "":
		return []string{KindDoc, KindMeeting}, true
	case KindDoc, KindMeeting, KindEvent:
		return []string{kind}, true
	default:
		return nil, false
	}
}

// EntryTime chooses an entry's modification time for recent feeds when requested, falling back to updated.
func EntryTime(en Entry, byModified bool) time.Time {
	if byModified && !en.ModifiedAt.IsZero() {
		return en.ModifiedAt
	}
	return en.Updated
}

// EntryObservedAt is the later of an entry's event/update time and the last time the source observed it.
func EntryObservedAt(en Entry) time.Time {
	if en.Updated.After(en.Seen) {
		return en.Updated
	}
	return en.Seen
}

// FilterObservedSince drops entries whose max(updated, seen) is before since. A zero since keeps every entry.
func FilterObservedSince(entries []Entry, since time.Time) []Entry {
	if since.IsZero() {
		return entries
	}
	return slices.DeleteFunc(slices.Clone(entries), func(en Entry) bool { return EntryObservedAt(en).Before(since) })
}

// BodylessEntriesPage returns one page of exact bodyless entries and the total before paging. It uses metadata only.
func (e *Engine) BodylessEntriesPage(ctx context.Context, kinds []string, excludeSource string, observedSince time.Time,
	hide func(sensitive bool, category string) bool, offset, limit int) ([]Entry, int, error) {
	found, err := e.bodylessItemsFiltered(ctx, kinds, excludeSource, -1, observedSince, hide)
	if err != nil {
		return nil, 0, err
	}
	total := len(found)
	start, end, _ := Page(total, max(0, offset), max(0, limit))
	out := make([]Entry, 0, end-start)
	for _, it := range found[start:end] {
		out = append(out, itemEntry(it.Kind, it))
	}
	return out, total, nil
}

// bodylessFilter narrows a bodyless-item read before its limit is applied. Hide receives the same effective
// sensitivity and category that kb.list derives from the item's own metadata, so callers never need a body read.
type bodylessFilter struct {
	observedSince time.Time
	hide          func(sensitive bool, category string) bool
}

// allows applies visibility first, then the observation-time floor. The memo is request-local and avoids resolving
// the same kind/id more than once when a caller evaluates linked evidence as well.
func (f bodylessFilter) allows(kind string, it *Item, memo *VisibilityMemo) bool {
	if f.hide != nil {
		en := itemEntry(kind, it)
		if memo.Hidden(kind, it.ID, func() bool { return f.hide(en.Sensitive, en.Category) }) {
			return false
		}
	}
	return f.observedSince.IsZero() || !bodylessObservedAt(it).Before(f.observedSince)
}

// bodylessObservedAt is the later of the item's event time and the last time the source observed it.
func bodylessObservedAt(it *Item) time.Time {
	if it.At.After(it.Seen) {
		return it.At
	}
	return it.Seen
}
