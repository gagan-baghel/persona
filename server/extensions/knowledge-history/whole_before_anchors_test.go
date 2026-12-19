package kbhistory

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

// Use one unfinished period even at a calendar boundary. The direct chat
// takes three pages and the group's only mention needs one positional read.
func interleavedHistory(t *testing.T) *historyTest {
	t.Helper()
	src := directChat(45)
	src.info.ID, src.info.History, src.info.HistoryAnchors = testSource, true, true
	src.chats = append(src.chats, history.HistoryChat{ID: "g", Kind: "group"})
	src.convs["g"] = historyConv("g", 11, recentStart(11, time.Minute), time.Minute)
	src.convs["g"][5].Mentioned = true
	ht := newHistoryTest(t, src)
	// Exercise checkpoint and selection changes immediately after the first page.
	ht.cfg.Sources[0].SwitchChatPages = &history.KBRange{1, 1}
	ht.selection(func(s *testSelection) {
		days := 3
		s.History = map[string]testHistorySelection{testSource: {BackDays: &days}}
	})
	ht.plan(true, nil)
	start, end := ht.e.CutoffFor(3), ht.clock.Now()
	writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
		Source: testSource, Since: start,
		Years: []historyAnchorYear{{Year: end.Year(), Since: start, Until: end,
			Periods: []historyAnchorPeriod{{Since: start, Until: end}}}},
	})
	src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		switch q.Cursor {
		case "":
			hit := history.HistoryAnchor{Chat: "g", Position: "5", Mention: true, At: src.convs["g"][5].At}
			return history.HistoryAnchors{Anchors: []history.HistoryAnchor{hit}, More: true, Next: "second"}, nil, true
		case "second":
			return history.HistoryAnchors{More: true, Next: "last"}, nil, true
		case "last":
			return history.HistoryAnchors{}, nil, true
		default:
			t.Fatalf("unexpected anchor cursor %q", q.Cursor)
			return history.HistoryAnchors{}, nil, true
		}
	}
	return ht
}

func TestWholeWritesBeforeAnchorsFinish(t *testing.T) {
	ht := interleavedHistory(t)
	src := ht.src
	// A newly discovered excluded chat can be merged without widening consent.
	src.chats = append(src.chats, history.HistoryChat{ID: "prior", Kind: Unlisted})
	src.convs["prior"] = src.convs["g"]
	ht.plan(true, map[string]string{"excluded": "off"})
	var calls []string
	var pacer *historyPacer
	var lock *historyLock
	previous := ht.clock.Now()
	record := func(call string) {
		t.Helper()
		if len(calls) == 0 {
			pacer, lock = ht.d.remotePacer, ht.d.lock
		}
		if lock == nil || pacer == nil || ht.d.remotePacer != pacer || ht.d.lock != lock || ht.clock.Now().Sub(previous) < 3*time.Second {
			t.Fatalf("lease or pacing changed on %s after %v", call, calls)
		}
		previous = ht.clock.Now()
		calls = append(calls, call)
	}
	src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
		record(q.Chat)
		switch q.Chat {
		case "g":
			// Listed personal chat g may read its known anchor window incrementally once anchor search
			// discovers its hit, while never degrading to a whole read or finishing before anchors.Done.
			if q.Around != "5" || ht.state("g").Positions == nil {
				t.Fatalf("personal read without positional anchor window: %+v, state=%+v", q, ht.state("g"))
			}
		case "prior":
			// Unlisted chats are still added only once anchor search completes.
			cache, err := loadHistoryAnchors(ht.data, testSource)
			if err != nil || !cache.covers(ht.e.CutoffFor(3)) || q.Around != "5" || ht.state(q.Chat).Positions == nil {
				t.Fatalf("unlisted personal read without a completed search and window: %+v, %v", q, err)
			}
			p, ok, err := ht.e.LoadPlan(testSource)
			if err != nil || !ok || p.ApprovedAt() == nil || chatOf(p, "excluded") == nil || chatOf(p, "excluded").Kind != Unlisted {
				t.Fatalf("missing plan update before unlisted personal read: %+v, %v", p, err)
			}
		}
		return history.HistoryPage{}, nil, false
	}
	answer := src.anchorHook
	src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		record("search")
		st := ht.d.status(testSource)
		if st.State != "running" {
			t.Fatalf("progress during search: %+v", st)
		}
		if q.Cursor == "" {
			if ht.state("a").Cursor != "30" || st.Written != 15 || !slices.Equal(ht.kept("a"), span(30, 44)) || ht.state("g").Positions != nil {
				t.Fatal("first whole page and cursor were not committed before search, or anchorless g ran early")
			}
		} else if ht.state("g").State == history.HistoryDone {
			t.Fatalf("personal chat g was marked done before anchor search finished: %+v", ht.state("g"))
		}
		page, err, ok := answer(q)
		if q.Cursor == "last" {
			page.Anchors = append(page.Anchors,
				history.HistoryAnchor{Chat: "excluded", Position: "1", Mine: true},
				history.HistoryAnchor{Chat: "prior", Position: "5", Mention: true})
		}
		return page, err, ok
	}
	ht.run()
	if len(calls) != 8 || calls[0] != "a" || calls[1] != "search" ||
		!slices.Contains(calls, "g") || !slices.Contains(calls, "prior") || src.most.Load() != 1 {
		t.Fatalf("unexpected call order or concurrency: %v", calls)
	}
	if st := ht.d.status(testSource); st.State != "done" || st.Calls != len(calls) || st.Written != 47 ||
		len(st.Chats) != 3 || !slices.Equal(ht.kept("prior"), []int{5}) || !slices.Equal(ht.kept("a"), span(0, 44)) || !slices.Equal(ht.kept("g"), []int{5}) {
		t.Fatalf("incomplete import: %+v", st)
	}
}

func TestAnchorDiscoveryKeepsCoveredApproval(t *testing.T) {
	ht := interleavedHistory(t)
	answer := ht.src.anchorHook
	ht.src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		page, err, ok := answer(q)
		if q.Cursor == "last" {
			page.Anchors = append(page.Anchors, history.HistoryAnchor{Chat: "new", Position: "5", Mention: true})
		}
		return page, err, ok
	}
	before, _, _ := ht.e.LoadPlan(testSource)
	ht.src.convs["new"] = ht.src.convs["g"]
	ht.run()
	p, ok, err := ht.e.LoadPlan(testSource)
	if strings.Count(readAllLogs(t, ht.data), `"event":"plan_expanded"`) != 1 {
		t.Fatal("missing expansion event")
	}
	if err != nil || !ok || p.ApprovedAt() == nil || !p.ApprovedAt().Equal(*before.ApprovedAt()) || len(ht.notices) != 0 {
		t.Fatalf("covered discovery lost approval: %v, %v", err, ht.notices)
	}
	if st := ht.state("a"); st.State != history.HistoryDone || !slices.Equal(ht.kept("a"), span(0, 44)) {
		t.Fatalf("chat a incomplete after approval: %+v", st)
	}
	for _, id := range []string{"g", "new"} {
		if st := ht.state(id); st.State != history.HistoryDone || st.Positions == nil || !slices.Equal(ht.kept(id), []int{5}) {
			t.Fatalf("missing approved window for %s: %+v", id, st)
		}
	}
	if ht.src.count("anchors") != 3 || ht.src.count("page a") != 3 || ht.d.status(testSource).State != "done" {
		t.Fatalf("unexpected work after approval: %v", ht.src.calls)
	}
}

func TestAnchorSearchContinuesWhileWholeWaits(t *testing.T) {
	for _, mode := range []string{"deferred", "retry"} {
		t.Run(mode, func(t *testing.T) {
			ht := interleavedHistory(t)
			ht.d.setStatus(testSource, func(st *sourceStatus) { st.RequeueDeferred = true })
			aPages := 0
			ht.src.hook = func(n int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
				if q.Chat == "a" {
					aPages++
				}
				if n == 1 {
					if mode == "retry" {
						return retryPage(7), nil, true
					}
					return history.HistoryPage{Deferred: true, DeferredReason: "local_gap"}, nil, true
				}
				if q.Chat == "a" && (mode != "retry" || ht.clock.Now().Before(ht.state("a").RetryAt)) {
					t.Fatalf("premature retry: %+v", q)
				}
				return history.HistoryPage{}, nil, false
			}
			answer := ht.src.anchorHook
			ht.src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
				st := ht.d.status(testSource)
				// Chat a must stay blocked on deferred/retry while search proceeds; listed chat g may read its
				// known anchor window incrementally once discovered, staying running until search finishes.
				if st.State != "running" || st.RequeueDeferred || st.Deferred != 1 || aPages != 1 ||
					ht.state("g").State == history.HistoryDone ||
					mode == "deferred" && st.DeferredChats != 1 ||
					mode == "retry" && (st.RetryChats != 1 || !ht.clock.Now().Before(ht.state("a").RetryAt)) {
					t.Fatalf("search blocked behind %s: %+v", mode, st)
				}
				return answer(q)
			}
			ht.run()
			st := ht.d.status(testSource)
			if ht.src.count("anchors") != 3 || ht.state("g").State != history.HistoryDone || st.Deferred != 1 || st.RetryChats != 0 {
				t.Fatalf("search or retry incomplete: %+v, %v", st, ht.src.calls)
			}
			if mode == "deferred" {
				if st.State != "deferred" || st.DeferredChats != 1 || ht.state("a").Finished() {
					t.Fatalf("lost deferral: %+v", st)
				}
				ht.d.setStatus(testSource, func(st *sourceStatus) { st.RequeueDeferred = true })
				ht.src.hook = nil
				ht.run()
				st = ht.d.status(testSource)
			}
			if st.State != "done" || st.DeferredChats != 0 || st.Deferred != 1 || st.RequeueDeferred || st.Written != 46 {
				t.Fatalf("unexpected final progress: %+v", st)
			}
		})
	}
}

func TestWholeAndAnchorCheckpointsResumeTogether(t *testing.T) {
	for _, interrupt := range []string{"stop", "cancel"} {
		t.Run(interrupt, func(t *testing.T) {
			ht := interleavedHistory(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var cursors []string
			answer := ht.src.anchorHook
			ht.src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
				cursors = append(cursors, q.Cursor)
				if len(cursors) == 1 {
					if interrupt == "cancel" {
						cancel()
					} else if err := writeStop(ht.e, stopRecord{At: ht.clock.Now(), By: "tool", historyReason: NewReason("stop_file")}); err != nil {
						t.Fatal(err)
					}
				}
				return answer(q)
			}
			err := ht.d.runOnce(ctx)
			if interrupt == "cancel" {
				endedWithoutStop(t, ht, err)
			} else {
				if err != nil || ht.d.status(testSource).State != "stopped" {
					t.Fatalf("STOP missed: %v, %v", err, ht.src.calls)
				}
				ht.run()
				if err := ht.e.RemoveStop(); err != nil {
					t.Fatal(err)
				}
			}
			cache, err := loadHistoryAnchors(ht.data, testSource)
			if err != nil || cache.Done || len(cache.Anchors) != 1 || cache.Years[0].Periods[0].Cursor != "second" ||
				ht.src.pages != 1 || ht.state("a").Cursor != "30" || !slices.Equal(ht.kept("a"), span(30, 44)) {
				t.Fatalf("missing checkpoints: %+v, %v, %v", cache, err, ht.src.calls)
			}
			if files, err := os.ReadDir(historyBackupDir(ht.data)); err != nil || len(files) != 1 {
				t.Fatalf("expected one backup before resume: %d, %v", len(files), err)
			}
			ht.d.remotePacer, ht.d.localPacer = nil, nil
			ht.src.hook = nil
			ht.d.instance = "test-2"
			before := len(ht.src.queries)
			ht.run()
			var firstA *history.HistoryQuery
			for i := before; i < len(ht.src.queries); i++ {
				if ht.src.queries[i].Chat == "a" {
					q := ht.src.queries[i]
					firstA = &q
					break
				}
			}
			if firstA == nil || firstA.Before != "30" {
				t.Fatalf("chat a did not resume from cursor 30: firstA=%+v queries=%+v", firstA, ht.src.queries[before:])
			}
			if !slices.Equal(ht.kept("a"), span(0, 44)) || ht.state("a").State != history.HistoryDone {
				t.Fatalf("chat a incomplete after resume: state=%+v kept=%v", ht.state("a"), ht.kept("a"))
			}
			if !slices.Equal(cursors, []string{"", "second", "last"}) || ht.src.pages != 4 || ht.d.status(testSource).State != "done" ||
				!slices.Equal(ht.kept("g"), []int{5}) {
				t.Fatalf("replayed or skipped progress: %v, %v", cursors, ht.src.calls)
			}
			ht.run()
			// Each new writer run still requires its own backup. Switching work
			// within a run and polling a finished source must not add backups.
			if files, err := os.ReadDir(historyBackupDir(ht.data)); err != nil || len(files) != 2 {
				t.Fatalf("expected one backup per writer run: %d, %v", len(files), err)
			}
		})
	}
}

func TestPersonalHistoryWithAndWithoutSearch(t *testing.T) {
	for _, mode := range []string{"positional", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			ht := interleavedHistory(t)
			ht.item("a", "off")
			ht.src.info.HistoryAnchors = mode == "positional"
			ht.run()
			if ht.d.status(testSource).State != "done" || ht.src.pages != 1 || !slices.Equal(ht.kept("g"), []int{5}) {
				t.Fatalf("personal import: %v", ht.src.calls)
			}
			q := ht.src.queries[0]
			if mode == "positional" {
				// Anchorless g starts after anchor page 1 discovers its hit; it reads Around="5"
				// incrementally once (after both archive lookups and the first anchor page), then finishes as
				// done after all 3 anchor pages complete.
				if ht.src.count("anchors") != 3 || q.Around != "5" || ht.src.count("archives") != 2 || slices.Index(ht.src.calls, "page g") != 3 {
					t.Fatalf("unexpected positional read: %v, %+v", ht.src.calls, q)
				}
			} else if ht.src.count("anchors") != 0 || q.Around != "" || ht.state("g").Filter == nil {
				t.Fatalf("legacy read changed: %v, %+v", ht.src.calls, q)
			}
		})
	}
}

// The saved context of a whole read must not select backward paging if the
// chat becomes personal between two search pages.
func TestWholeNarrowedDuringAnchorSearch(t *testing.T) {
	ht := interleavedHistory(t)
	answer := ht.src.anchorHook
	ht.src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		page, err, ok := answer(q)
		if q.Cursor == "" {
			ht.item("a", "anchor")
		}
		if q.Cursor == "last" {
			page.Anchors = append(page.Anchors, history.HistoryAnchor{Chat: "a", Position: "5", Mention: true})
		}
		return page, err, ok
	}
	ht.src.hook = func(n int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
		if n > 1 && q.Chat == "a" && (ht.src.count("anchors") != 3 || q.Around != "5") {
			t.Fatalf("personal read escaped the search window: %+v", q)
		}
		return history.HistoryPage{}, nil, false
	}
	ht.run()
	if st := ht.state("a"); st.State != history.HistoryDone || st.Positions == nil || st.Written != 16 ||
		!slices.Equal(ht.kept("a"), append([]int{5}, span(30, 44)...)) {
		t.Fatalf("narrowed chat: %+v, %v", st, ht.src.calls)
	}
}

// Simulate a restart after the last search save but before the plan save.
func TestCompletedSearchRecoversMissingChat(t *testing.T) {
	for _, state := range []string{history.HistoryRunning, history.HistoryDone} {
		t.Run(state, func(t *testing.T) {
			src := directChat(45)
			ht := newHistoryTest(t, src)
			src.info.HistoryAnchors = true
			p := ht.plan(true, nil)
			sel := ht.e.Selection()
			need := Need(sel, testSource, *chatOf(p, "a"))
			st := history.HistoryState{Source: testSource, State: state, Mode: history.HistoryFull, Plan: &need}
			if state == history.HistoryRunning {
				st.Cursor = "30"
			}
			if err := ht.e.PutHistoryState(archiveID(testSource, "a"), st); err != nil {
				t.Fatal(err)
			}
			cut := ht.e.CutoffFor(unlistedNeed(sel, testSource).Days)
			cache := &historyAnchorsCache{Source: testSource, Done: true, Since: cut,
				Years:   []historyAnchorYear{{Year: ht.clock.Now().Year(), Since: cut, Until: ht.clock.Now(), Done: true, Hits: 1}},
				Anchors: []history.HistoryAnchor{{Chat: "missing", Position: "5", Mention: true}}}
			saveAnchorJournalTestCache(t, ht.data, cache, 0)
			ht.run()
			p, ok, err := ht.e.LoadPlan(testSource)
			if err != nil || !ok || p.ApprovedAt() == nil || chatOf(p, "missing") == nil || len(ht.notices) != 0 || src.count("anchors") != 0 || src.count("page missing") == 0 || ht.state("a").State != history.HistoryDone {
				t.Fatalf("missing work on restart: %v, %v", err, src.calls)
			}
		})
	}
}

func TestWholeCursorClearedWithoutBufferedContext(t *testing.T) {
	for _, mode := range []string{"empty page", "zero context"} {
		t.Run(mode, func(t *testing.T) {
			ht := interleavedHistory(t)
			if mode == "zero context" {
				ht.selection(func(s *testSelection) {
					r := s.Messages.Rules["mine"]
					r.Context = intPtr(0)
					s.Messages.Rules["mine"] = r
				})
			}
			ht.src.hook = func(n int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
				if n == 1 && mode == "empty page" {
					return history.HistoryPage{More: true, Older: "9000"}, nil, true
				}
				// Once anchor page 1 narrows chat a and discovers its hit at position 5, chat a reads
				// Around="5" incrementally with the stale whole cursor cleared (and finishes only at anchors.Done).
				if n > 1 && q.Chat == "a" && (q.Around != "5" || ht.state("a").Cursor != "" || ht.src.count("anchors") < 1) {
					t.Fatalf("whole cursor leaked into personal read: %+v, %+v", q, ht.state("a"))
				}
				return history.HistoryPage{}, nil, false
			}
			answer := ht.src.anchorHook
			ht.src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
				page, err, ok := answer(q)
				if q.Cursor == "" {
					st := ht.state("a")
					if mode == "empty page" && (st.Cursor != "9000" || st.Filter == nil || st.Filter.Read != 0) ||
						mode == "zero context" && (st.Cursor != "30" || st.Filter != nil) {
						t.Fatalf("unexpected whole checkpoint: %+v", st)
					}
					ht.item("a", "anchor")
					page.Anchors = append(page.Anchors, history.HistoryAnchor{Chat: "a", Position: "5", Mention: true})
				}
				return page, err, ok
			}
			ht.run()
			if st := ht.state("a"); st.State != history.HistoryDone || st.Cursor != "" || st.Positions == nil || ht.src.count("page a") != 2 {
				t.Fatalf("missing personal window: %+v, %v", st, ht.src.calls)
			}
		})
	}
}

// The approved four-day plan starts with a narrower three-day selection.
// Changing it after the first whole page must start a search before any window.
func TestWholeNarrowedStartsSearch(t *testing.T) {
	src := directChat(45)
	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].SwitchChatPages = &history.KBRange{1, 1}
	src.info.HistoryAnchors = true
	setDays := func(days int) {
		ht.selection(func(s *testSelection) {
			s.History = map[string]testHistorySelection{testSource: {BackDays: &days}}
		})
	}
	setDays(4)
	ht.plan(true, nil)
	setDays(3)
	cut := ht.e.CutoffFor(3)
	cache := &historyAnchorsCache{Source: testSource, Since: cut, Done: true, Years: historyYears(ht.clock.Now(), cut, time.UTC)}
	for i := range cache.Years {
		y := &cache.Years[i]
		y.Done, y.Hits, y.Periods = true, 1, nil
	}
	saveAnchorJournalTestCache(t, ht.data, cache, 0)
	src.hook = func(n int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
		if n == 1 {
			if src.count("anchors") != 0 || q.Around != "" {
				t.Fatal("search already active before narrowing")
			}
			setDays(4)
			ht.item("a", "anchor")
		} else {
			c, err := loadHistoryAnchors(ht.data, testSource)
			if err != nil || !c.covers(ht.e.CutoffFor(4)) || q.Around != "5" {
				t.Fatalf("read before extended coverage: %+v, %v", q, err)
			}
		}
		return history.HistoryPage{}, nil, false
	}
	src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		return history.HistoryAnchors{Anchors: []history.HistoryAnchor{{Chat: "a", Position: "5", Mention: true}}}, nil, true
	}
	ht.run()
	if src.count("anchors") == 0 || src.pages != 2 || ht.state("a").State != history.HistoryDone {
		t.Fatalf("missing search or window: %v", src.calls)
	}
}

func TestWholeWritesBeforeResumingJournalMonth(t *testing.T) {
	src := directChat(45)
	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].SwitchChatPages = &history.KBRange{1, 1}
	src.info.HistoryAnchors = true
	ht.plan(true, nil)
	now := ht.clock.Now()
	sel := ht.e.Selection()
	start := ht.e.CutoffFor(unlistedNeed(sel, testSource).Days)
	cache := &historyAnchorsCache{Source: testSource, Since: start, Years: historyYears(now, start, time.UTC)}
	// Leave one month unfinished in the previous year. Its cursor and hit
	// are in a delta, while the completed months are in the snapshot.
	for i := range cache.Years {
		y := &cache.Years[i]
		for j := range y.Periods {
			y.Periods[j].Done = true
		}
		aggregateHistoryAnchorYear(y)
	}
	y := &cache.Years[1]
	month := &y.Periods[4]
	month.Done = false
	aggregateHistoryAnchorYear(y)
	saveAnchorJournalTestCache(t, ht.data, cache, 0)
	month.Cursor = "resume-month"
	cache.addAnchor(history.HistoryAnchor{Chat: "a", Position: "8", At: month.Since, Mine: true})
	month.Hits = 1
	aggregateHistoryAnchorYear(y)
	saveAnchorJournalTestCache(t, ht.data, cache, 1)
	if cache.Format != historyAnchorFormat || cache.appendBytes == 0 {
		t.Fatal("missing journal delta")
	}
	src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		if !q.Since.Equal(month.Since) || !q.Until.Equal(month.Until) || q.Cursor != "resume-month" ||
			ht.state("a").Cursor != "30" || !slices.Equal(ht.kept("a"), span(30, 44)) {
			t.Fatalf("replayed a completed month or delayed the first whole page: %+v", q)
		}
		return history.HistoryAnchors{}, nil, true
	}
	ht.run()
	got, err := loadHistoryAnchors(ht.data, testSource)
	if err != nil || !got.Done || len(got.Anchors) != 1 || got.Years[1].Hits != 1 ||
		src.count("anchors") != 1 || !slices.Equal(ht.kept("a"), span(0, 44)) {
		t.Fatalf("journal resume: %+v, %v, %v", got, err, src.calls)
	}
}

func TestInactivePersonalReadsDoNotExtendCompletedSearch(t *testing.T) {
	for _, state := range []string{history.HistoryDone, history.HistoryDeferred} {
		t.Run(state, func(t *testing.T) {
			src := directChat(45)
			ht := newHistoryTest(t, src)
			src.info.HistoryAnchors = true
			src.chats = append(src.chats, history.HistoryChat{ID: "g", Kind: "group", Source: "other"})
			ht.selection(func(s *testSelection) {
				s.Messages.Sources = map[string]map[string]testMessageRule{testSource: {
					"mine": {On: true, Days: intPtr(3)}, "mentions": {On: true, Days: intPtr(3)},
				}}
			})
			p := ht.plan(true, nil)
			sel := ht.e.Selection()
			need := Need(sel, testSource, *chatOf(p, "g"))
			if !need.Personal || need.Days <= 3 || unlistedNeed(sel, testSource).Days != 3 {
				t.Fatal("expected a longer personal horizon")
			}
			st := history.HistoryState{Source: "other", State: state, Mode: history.HistoryAnchorMode, Plan: &need}
			if err := ht.e.PutHistoryState(archiveID("other", "g"), st); err != nil {
				t.Fatal(err)
			}
			cut := ht.e.CutoffFor(3)
			cache := &historyAnchorsCache{Source: testSource, Done: true, Since: cut,
				Years: []historyAnchorYear{{Year: ht.clock.Now().Year(), Since: cut, Until: ht.clock.Now(), Done: true}}}
			saveAnchorJournalTestCache(t, ht.data, cache, 0)
			src.anchorHook = func(history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
				t.Fatal("inactive chat reopened a completed search")
				return history.HistoryAnchors{}, nil, true
			}
			ht.run()
			ht.run()
			if ht.d.status(testSource).State != state || src.pages != 3 || src.count("page g") != 0 {
				t.Fatalf("inactive chat changed status or work: %+v, %v", ht.d.status(testSource), src.calls)
			}
		})
	}
}

func TestHistoryLiveRequeueDuringRemoteAnchorRest(t *testing.T) {
	ht := interleavedHistory(t)
	ht.src.info.HistoryFill = "local"
	ht.src.pageCap = 10 // Keep a second page to defer even with a 200-message local request.
	end := ht.clock.Now().Add(10 * time.Minute)
	ht.d.setStatus(testSource, func(st *sourceStatus) {
		st.Pace = &historyPaceState{Waiting: "resting", NotBefore: end}
	})
	requested, resumed := false, false
	ht.d.sleep = func(ctx context.Context, d time.Duration) error {
		if !requested && ht.d.status(testSource).State == "resting" && ht.state("a").State == history.HistoryDeferred {
			requestLiveRequeue(t, ht)
			requested = true
		}
		return ht.clock.Sleep(ctx, d)
	}
	ht.src.hook = func(n int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
		if n == 2 {
			return history.HistoryPage{Deferred: true, DeferredReason: "local_gap"}, nil, true
		}
		if n == 3 {
			resumed = true
			if !requested || q.Chat != "a" || q.Before != "30" || !ht.clock.Now().Before(end) || ht.d.status(testSource).RequeueDeferred {
				t.Fatalf("local work did not resume during remote rest: %+v", q)
			}
		}
		return history.HistoryPage{}, nil, false
	}
	answer := ht.src.anchorHook
	ht.src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		if ht.clock.Now().Before(end) {
			t.Fatal("remote rest was cut short")
		}
		return answer(q)
	}
	ht.run()
	if !resumed || ht.src.count("anchors") != 3 || ht.src.most.Load() != 1 || ht.d.status(testSource).State != "done" || !slices.Equal(ht.kept("a"), span(0, 44)) {
		t.Fatalf("unexpected import %v", ht.src.calls)
	}
}

func TestReadyHistoryYieldsToAnchorSearch(t *testing.T) {
	ht := interleavedHistory(t)
	ht.cfg.Sources[0].SwitchChatPages = nil
	ht.src.convs["a"] = historyConv("a", 165, recentStart(165, time.Minute), time.Minute)
	answer := ht.src.anchorHook
	var pagesAtSearch []int
	ht.src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		pagesAtSearch = append(pagesAtSearch, ht.src.pages)
		page, err, ok := answer(q)
		page.Anchors = nil
		return page, err, ok
	}
	ht.run()
	if !slices.Equal(pagesAtSearch, []int{3, 6, 9}) || !slices.Equal(ht.kept("a"), span(0, 164)) || ht.d.status(testSource).State != "done" {
		t.Fatalf("search checkpoints %v, calls %v", pagesAtSearch, ht.src.calls)
	}
}

func TestSearchPageBudgets(t *testing.T) {
	for _, tc := range []struct{ hits, want int }{{0, 3}, {7, 10}, {60, 50}} {
		ht := interleavedHistory(t)
		ht.cfg.Sources[0].SwitchChatPages = &history.KBRange{100, 100}
		src := ht.src
		src.info.HistoryFill = "ephemeral"
		src.convs["a"] = historyConv("a", 930, recentStart(930, time.Minute), time.Minute)
		reader := &fakeHistory{convs: src.convs}
		src.hook = func(n int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
			page, err := reader.Page(context.Background(), testSource, q)
			page.LocalOnly = n <= tc.hits
			return page, err, true
		}
		anchor := src.anchorHook
		searched := false
		src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
			searched = true
			if q.Cursor == "" && src.pages != tc.want {
				t.Fatalf("%d local pages: yielded after %d, want %d", tc.hits, src.pages, tc.want)
			}
			return anchor(q)
		}
		ht.run()
		if !searched {
			t.Fatal("search never ran")
		}
	}
}

func TestAnchorDiscoveryRejectsOverride(t *testing.T) {
	ht := interleavedHistory(t)
	ht.item("new", "full")
	answer := ht.src.anchorHook
	ht.src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		page, err, ok := answer(q)
		if q.Cursor == "last" {
			page.Anchors = append(page.Anchors, history.HistoryAnchor{Chat: "new", Position: "5", Mention: true})
		}
		return page, err, ok
	}
	ht.run()
	ht.run()
	p, _, _ := ht.e.LoadPlan(testSource)
	st := ht.d.status(testSource)
	if p.ApprovedAt() != nil || ht.src.count("page new") != 0 || len(ht.notices) != 1 || st.State != "not_approved" || st.LastStop == nil || st.LastStop.Code != "plan_changed" {
		t.Fatalf("unexpected expansion: %v, %v, %v", ht.src.calls, ht.notices, st.LastStop)
	}
}
