package feedwindow

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// PageStore reads a bounded page of changes in a feed. Stores without it can still serve unpaged reads.
type PageStore interface {
	FeedPage(context.Context, string, time.Time, time.Time, time.Time, string, int) ([]db.FeedRow, error)
}

// SortItems puts feed items in their original chronological order.
func SortItems(items []assistantwire.FeedItem) {
	slices.SortStableFunc(items, func(a, b assistantwire.FeedItem) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.ID, b.ID))
	})
}

// Page returns the first limit items and a cursor when more items remain.
func (c Cursor) Page(items []assistantwire.FeedItem, limit int) ([]assistantwire.FeedItem, string) {
	if len(items) <= limit {
		return items, ""
	}
	last := items[limit-1]
	return items[:limit], c.Next(last.At, last.ID)
}

// MergeOpen adds open items that survived projection and are new to the page.
func MergeOpen(open, page []assistantwire.FeedItem) []assistantwire.FeedItem {
	seen := make(map[string]bool, len(page))
	for _, item := range page {
		seen[item.ID] = true
	}
	open = slices.DeleteFunc(open, func(it assistantwire.FeedItem) bool {
		return it.Kind == "message" && !Unanswered(it.Body) || seen[it.ID]
	})
	items := append(open, page...)
	SortItems(items)
	return items
}

// PlanRefs collects the distinct plan IDs named by the items and any explicit references.
func PlanRefs(items []assistantwire.FeedItem, extra []string) []string {
	var ids []string
	seen := map[string]bool{}
	add := func(id string) {
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	for _, it := range items {
		if it.Kind == "plan" {
			add(it.Ref)
		}
	}
	for _, id := range extra {
		add(id)
	}
	return ids
}

// FilterViewSnapshot leaves only the views and actions visible to the caller.
func FilterViewSnapshot[V, A any](views map[string]V, actions map[string]A, hidden func(string) bool) {
	for id := range views {
		if hidden(id) {
			delete(views, id)
		}
	}
	for key := range actions {
		if hidden(key) {
			delete(actions, key)
		}
	}
}
