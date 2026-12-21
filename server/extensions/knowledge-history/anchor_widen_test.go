package kbhistory

import (
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

func TestHistoryWidenBackDaysSearchesOlderUnlistedAnchors(t *testing.T) {
	setup := func(t *testing.T, dmItemDays *int) (*historyTest, *fakeHistory, history.SourceMessage) {
		t.Helper()
		dmMsgs := dailyConv("a", 120)
		// An unlisted group the account left: its owner message is 70 days ago (outside 30 days, inside 100 days).
		goneMsgs := dailyConv("gone", 120, 49)
		anchorMsg := goneMsgs[49]
		allAnchors := []history.HistoryAnchor{{
			Chat:     "gone",
			Position: anchorMsg.Position,
			At:       anchorMsg.At,
			Mine:     true,
			Message:  &anchorMsg,
		}}
		src := &fakeHistory{
			info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true},
			chats: []history.HistoryChat{{ID: "a", Kind: "dm"}},
			convs: map[string][]history.SourceMessage{"a": dmMsgs, "gone": goneMsgs},
			anchorHook: func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
				var hits []history.HistoryAnchor
				for _, a := range allAnchors {
					if !a.At.Before(q.Since) && !a.At.After(q.Until) {
						hits = append(hits, a)
					}
				}
				return history.HistoryAnchors{Anchors: hits}, nil, true
			},
		}
		ht := newHistoryTest(t, src)
		ht.selection(func(s *testSelection) {
			days := 30
			s.History = map[string]testHistorySelection{testSource: {BackDays: &days}}
			if dmItemDays != nil {
				s.SetItem(testSelectionItem{Source: testSource, ID: "a", Read: true, Store: true, Days: dmItemDays})
			}
		})
		ht.plan(true, nil)
		ht.run()
		// Initial 30-day import completes without discovering the 70-day-old unlisted chat.
		if p, _, _ := ht.e.LoadPlan(testSource); p == nil || chatOf(p, "gone") != nil {
			t.Fatalf("unexpected unlisted chat in 30-day pass: %+v", p)
		}
		return ht, src, anchorMsg
	}

	setBack := func(ht *historyTest, days int) {
		ht.selection(func(s *testSelection) {
			s.History = map[string]testHistorySelection{testSource: {BackDays: &days}}
		})
	}

	t.Run("whole_listed_chat_widens_back_days", func(t *testing.T) {
		ht, _, anchorMsg := setup(t, nil)

		setBack(ht, 100)
		ht.run() // revokes approval because selection widened
		if p, _, _ := ht.e.LoadPlan(testSource); p == nil || p.ApprovedAt() != nil {
			t.Fatalf("expected approval revoked after widening: %+v", p)
		}
		ht.plan(true, nil)
		ht.run()

		p, _, _ := ht.e.LoadPlan(testSource)
		if p == nil || chatOf(p, "gone") == nil || chatOf(p, "gone").Kind != Unlisted {
			t.Fatalf("widening back_days did not discover older unlisted chat: %+v", p)
		}
		// Approving the plan with the newly discovered unlisted chat imports its window.
		ht.approve(p)
		ht.run()
		if got := ht.kept("gone"); !slices.Contains(got, 49) {
			t.Fatalf("unlisted chat anchor pos 49 (%s) not imported: kept %v", anchorMsg.At, got)
		}
	})

	t.Run("listed_chats_already_done_widens_back_days", func(t *testing.T) {
		dmDays := 30
		ht, src, anchorMsg := setup(t, &dmDays)

		// Widening back_days leaves DM "a" done (per-item 30d), while Unlisted widens to 100d.
		setBack(ht, 100)
		ht.run() // revokes approval because Unlisted widened
		if p, _, _ := ht.e.LoadPlan(testSource); p == nil || p.ApprovedAt() != nil {
			t.Fatalf("expected approval revoked after widening unlisted window: %+v", p)
		}
		ht.plan(true, nil)
		ht.run()

		p, _, _ := ht.e.LoadPlan(testSource)
		if p == nil || chatOf(p, "gone") == nil || chatOf(p, "gone").Kind != Unlisted {
			t.Fatalf("finished() skipped anchor search after widening unlisted window: %+v", p)
		}
		ht.approve(p)
		ht.run()
		if got := ht.kept("gone"); !slices.Contains(got, 49) {
			t.Fatalf("unlisted chat anchor pos 49 (%s) not imported: kept %v", anchorMsg.At, got)
		}

		// Widening again with no older hits finishes cleanly without re-searching on subsequent ticks.
		setBack(ht, 150)
		ht.run()
		ht.plan(true, nil)
		ht.run()
		anchorCalls := src.count("anchors")
		ht.run()
		if got := src.count("anchors"); got != anchorCalls {
			t.Fatalf("repeated anchor search after cache covered widened cutoff: %d -> %d", anchorCalls, got)
		}
	})
}

func TestHistoryAnchorsReachResetsExtendedYearStats(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	cut30 := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	cut120 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)

	c := &historyAnchorsCache{Source: testSource}
	c.reach(now, cut30, time.UTC)
	if len(c.Years) != 1 {
		t.Fatalf("years = %+v, want 1", c.Years)
	}
	c.Years[0].Done = true
	c.Years[0].Hits = 3
	c.Years[0].Partial = true
	c.Years[0].Cursor = "cur-1"
	c.Done = true

	c.reach(now, cut120, time.UTC)
	y := c.Years[0]
	if c.Done || y.Done || y.Cursor != "" || y.Hits != 0 || y.Partial || !y.Since.Equal(cut120) {
		t.Fatalf("extended year not cleanly reset: cache.Done=%v year=%+v", c.Done, y)
	}
}
