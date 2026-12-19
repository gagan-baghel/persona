package feed

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/feedwindow"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// feedOpenStore reads what a bounded feed read keeps from before its window (db.FeedOpen).
type feedOpenStore interface {
	FeedOpen(context.Context, string, time.Time, time.Time, int) ([]db.FeedRow, error)
}

func inFeedWindow(it assistantwire.FeedItem, c feedwindow.Cursor, planAt *time.Time) bool {
	within := func(at *time.Time) bool { return at != nil && at.After(c.Since()) && !at.After(c.Until()) }
	return !it.At.After(c.Until()) && (it.At.After(c.Since()) ||
		it.Kind == feedPlan && within(planAt) || it.Kind == feedMessage &&
		(within(cardSentAt(it)) || within(cardChangedAt(it))))
}

// Page is a page of the conversation's feed in the window now and the clear floor (clearAt, beforeClear)
// leave. It preserves since and until across every page. The cursor advances by (at,id), never by since: old updates
// may fill an entire first page.
func (s *Component) Page(ctx context.Context, conversation string, since time.Time, cursor string, now time.Time, clearAt *time.Time, beforeClear bool) ([]assistantwire.FeedItem, string, error) {
	c, ok := feedwindow.Start(conversation, since, now, clearAt, beforeClear)
	if cursor != "" {
		var err error
		if c, err = feedwindow.Resume(cursor, conversation, clearAt, beforeClear); err != nil {
			return nil, "", err
		}
	} else if !ok {
		return []assistantwire.FeedItem{}, "", nil
	}
	var items []assistantwire.FeedItem
	if st := s.host.Store(); st != nil {
		ps, ok := st.(feedwindow.PageStore)
		if !ok {
			return nil, "", errors.New("feed pagination requires a compatible store")
		}
		afterAt, afterID := c.After()
		rows, err := ps.FeedPage(ctx, conversation, c.Since(), c.Until(), afterAt, afterID, feedPage+1)
		if err != nil {
			return nil, "", err
		}
		for _, row := range rows {
			items = append(items, feedwindow.FeedItemOfRow(row))
		}
	} else {
		items = s.host.KeptFeed(conversation, func(it assistantwire.FeedItem, planAt *time.Time, _ bool) bool {
			return c.Follows(it.At, it.ID) && inFeedWindow(it, c, planAt)
		})
		feedwindow.SortItems(items)
	}
	items, next := c.Page(items, feedPage)
	return s.host.Shown(ctx, conversation, items), next, nil
}

// OpenFeed is page with what a bounded feed read adds from before its window: the cards in (floor, before] that
// still ask something of the owner (feedwindow.Open), at most the newest feedPage, as the apps read them, all in
// (at, id) order. A card page already has (an older one changed in the window) is not repeated.
func (s *Component) OpenFeed(ctx context.Context, conversation string, before time.Time, floor *time.Time, page []assistantwire.FeedItem) ([]assistantwire.FeedItem, error) {
	var after time.Time
	if floor != nil {
		after = *floor
	}
	var items []assistantwire.FeedItem
	if st := s.host.Store(); st != nil {
		fo, ok := st.(feedOpenStore)
		if !ok {
			return page, nil
		}
		rows, err := fo.FeedOpen(ctx, conversation, after, before, feedPage)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			items = append(items, feedwindow.FeedItemOfRow(row))
		}
	} else {
		openPlans := map[string]bool{}
		items = s.host.KeptFeed(conversation, func(it assistantwire.FeedItem, _ *time.Time, open bool) bool {
			if it.At.After(after) && !it.At.After(before) {
				openPlans[it.Ref] = open
				return true
			}
			return false
		})
		items = slices.DeleteFunc(items, func(it assistantwire.FeedItem) bool {
			return !feedwindow.Open(it.Kind, openPlans[it.Ref], s.host.TodoOpen(it.Ref), it.Body)
		})
		feedwindow.SortItems(items)
		items = items[max(0, len(items)-feedPage):]
	}
	return feedwindow.MergeOpen(s.host.Shown(ctx, conversation, items), page), nil
}
