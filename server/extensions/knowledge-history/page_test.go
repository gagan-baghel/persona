package kbhistory

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

// A page in flight can outlive its source or its approval. Neither the
// response nor its cursor belongs to the next run.
func TestHistoryPageLosesApproval(t *testing.T) {
	for _, change := range []string{"source removed", "chat excluded", "replaced plan"} {
		t.Run(change, func(t *testing.T) {
			src := directChat(45)
			ht := newHistoryTest(t, src)
			ht.plan(true, nil)
			sources := ht.cfg.Sources
			src.hook = func(n int, _ history.HistoryQuery) (history.HistoryPage, error, bool) {
				if n == 2 {
					switch change {
					case "source removed":
						ht.cfg.Sources = nil
					case "chat excluded":
						ht.item("a", "off")
					case "replaced plan":
						ht.plan(true, nil)
					}
				}
				return history.HistoryPage{}, nil, false
			}
			ht.run()
			st := ht.state("a")
			if src.pages != 2 || st.Cursor != "30" || st.Read != 15 || st.Written != 15 || !slices.Equal(ht.kept("a"), span(30, 44)) {
				t.Fatalf("stale page consumed: calls %v, state %+v, kept %v", src.calls, st, ht.kept("a"))
			}
			ht.cfg.Sources = sources
			if change == "chat excluded" {
				ht.item("a", "full")
			}
			ht.run()
			if len(src.queries) < 3 || src.queries[2].Before != "30" || !slices.Equal(ht.kept("a"), span(0, 44)) {
				t.Fatalf("resume: %+v, kept %v", src.queries, ht.kept("a"))
			}
		})
	}
}

func TestHistoryExclusionDuringPageWait(t *testing.T) {
	src := directChat(30)
	ht := newHistoryTest(t, src)
	ht.plan(true, nil)
	ht.d.sleep = func(ctx context.Context, d time.Duration) error {
		if src.pages == 1 {
			ht.item("a", "off")
		}
		return ht.clock.Sleep(ctx, d)
	}
	ht.run()
	if src.pages != 1 || ht.state("a").Cursor != "15" {
		t.Fatalf("requested a page after exclusion: %+v", src.queries)
	}
}

// Resume a checkpoint predating raw IDs. Overlapping pages can be larger
// than the requested limit, and a cursor is opaque even when it looks numeric.
func TestHistoryLegacyCursorAndOverlappingPages(t *testing.T) {
	src := directChat(30)
	ht := newHistoryTest(t, src)
	p := ht.plan(true, nil)
	sel := ht.e.Selection()
	need := Need(sel, testSource, *chatOf(p, "a"))
	st := history.HistoryState{Source: testSource, Plan: &need, State: history.HistoryPaused, Cursor: "old/+==:12"}
	if err := ht.e.PutHistoryState(archiveID(testSource, "a"), st); err != nil {
		t.Fatal(err)
	}
	msgs := src.convs["a"]
	src.hook = func(n int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
		switch q.Before {
		case st.Cursor:
			return history.HistoryPage{Messages: msgs[15:], More: true, Older: "page-B"}, nil, true
		case "page-B":
			return history.HistoryPage{Messages: msgs[10:18], More: true, Older: "page-C"}, nil, true
		case "page-C":
			return history.HistoryPage{Messages: msgs[:10]}, nil, true
		}
		t.Fatalf("unexpected cursor on page %d: %q", n, q.Before)
		return history.HistoryPage{}, nil, false
	}
	ht.run()
	ht.run()
	got := ht.state("a")
	if src.pages != 3 || got.State != history.HistoryDone || got.Read != 33 || got.Written != 30 || !slices.Equal(ht.kept("a"), span(0, 29)) {
		t.Fatalf("queries %+v, state %+v, kept %v", src.queries, got, ht.kept("a"))
	}
}

// A legacy checkpoint has no raw source ID. A conflicting archive at the
// normalized path must never lend its cursor to a different conversation.
func TestHistoryLegacyCursorRejectsConflictingArchive(t *testing.T) {
	src := directChat(30)
	ht := newHistoryTest(t, src)
	p := ht.plan(true, nil)
	sel := ht.e.Selection()
	need := Need(sel, testSource, *chatOf(p, "a"))
	id := archiveID(testSource, "a")
	if err := ht.e.PutChat(&testChat{ID: id, Source: testSource, SourceID: "a.", Kind: "dm"}); err != nil {
		t.Fatal(err)
	}
	st := history.HistoryState{Source: testSource, State: history.HistoryPaused, Plan: &need, Cursor: "15"}
	if err := ht.e.PutHistoryState(id, st); err != nil {
		t.Fatal(err)
	}
	ht.run()
	if src.pages != 0 || ht.state("a").Cursor != "15" {
		t.Fatalf("legacy cursor escaped to another chat: %+v", src.queries)
	}
}

func TestHistoryRepeatedPageDoesNotCommitTwice(t *testing.T) {
	src := directChat(30)
	ht := newHistoryTest(t, src)
	ht.plan(true, nil)
	src.hook = func(n int, _ history.HistoryQuery) (history.HistoryPage, error, bool) {
		if n > 2 {
			t.Fatal("retried a stuck cursor")
		}
		return history.HistoryPage{Messages: src.convs["a"][15:], More: true, Older: "unchanged"}, nil, true
	}
	ht.run()
	ht.run()
	st := ht.state("a")
	if src.pages != 2 || st.LastError != "cursor_stuck" || st.Cursor != "unchanged" || st.Read != 15 || st.Written != 15 || !slices.Equal(ht.kept("a"), span(15, 29)) {
		t.Fatalf("duplicate page: calls %v, state %+v", src.calls, st)
	}
}

// A source stop applies to the whole import even when the current chat
// has just been excluded. No part of the response can advance the cursor.
func TestHistoryPageStopDuringExclusion(t *testing.T) {
	src := directChat(30)
	ht := newHistoryTest(t, src)
	ht.plan(true, nil)
	src.hook = func(n int, _ history.HistoryQuery) (history.HistoryPage, error, bool) {
		if n == 2 {
			ht.item("a", "off")
			return history.HistoryPage{Pace: &history.Pace{Stop: true}}, nil, true
		}
		return history.HistoryPage{}, nil, false
	}
	ht.run()
	stop, stopped := readStop(ht.e)
	if !stopped || stop.Code != "source_stop" || ht.state("a").Cursor != "15" {
		t.Fatalf("stop %+v, state %+v", stop, ht.state("a"))
	}
}
