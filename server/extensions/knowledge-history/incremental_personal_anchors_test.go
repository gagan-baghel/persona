package kbhistory

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

// While account-wide anchor search is still in progress (!anchors.Done) under fill="local" and profile="careful",
// an approved personal chat with pre-cached numeric anchors runs immediately on localPacer (never degrading to a
// whole read), leaves history_anchors strictly on remotePacer, stays HistoryRunning (never HistoryDone) after
// finishing its currently known window, and does not busy-spin while waiting for the search to complete.
func TestIncrementalPersonalDualTrackLocalPacerAndCarefulAnchors(t *testing.T) {
	const total = 300
	msgs := historyConv("g", total, recentStart(total, time.Minute), time.Minute, 240)
	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
		chats: []history.HistoryChat{{ID: "g", Kind: "group"}},
		convs: map[string][]history.SourceMessage{"g": msgs},
	}

	var pageTimes []time.Time
	var pageLimits []int
	var pageQueries []history.HistoryQuery
	var anchorTimes []time.Time
	var anchorLimits []int

	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].Profile = historyProfileCareful
	ht.cfg.Sources[0].PageLimit = 0 // track defaults: 100 local, 50 remote
	noQuiet := history.KBRange{0, 0}
	ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
	ht.selection(func(s *testSelection) {
		days := 3
		s.History = map[string]testHistorySelection{
			testSource: {
				BackDays: &days,
				Messages: historyMessages(t, intPtr(5), intPtr(0), false),
			},
		}
	})
	ht.plan(true, nil)

	// Pre-populate an unfinished anchor cache carrying one known numeric anchor at position 240.
	cut, end := ht.e.CutoffFor(3), ht.clock.Now()
	writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
		Source: testSource,
		Since:  cut,
		Done:   false,
		Years: []historyAnchorYear{{
			Year:    end.Year(),
			Since:   cut,
			Until:   end,
			Hits:    1,
			Periods: []historyAnchorPeriod{{Since: cut, Until: end, Cursor: "resume-1", Hits: 1}},
		}},
		Anchors: []history.HistoryAnchor{
			{Chat: "g", Position: "240", Mine: true, At: msgs[240].At},
		},
	})

	src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
		if q.Chat == "g" {
			pageTimes = append(pageTimes, src.clock.Now())
			pageLimits = append(pageLimits, q.Limit)
			pageQueries = append(pageQueries, q)
		}
		return history.HistoryPage{}, nil, false
	}
	src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		anchorTimes = append(anchorTimes, src.clock.Now())
		anchorLimits = append(anchorLimits, q.Limit)
		// By the time the first careful remote anchor call runs (>= 2 s), chat g must already have read its
		// pre-cached window on localPacer, yet stay HistoryRunning (never HistoryDone) with WindowsDone=false.
		st := ht.state("g")
		if st.State != history.HistoryRunning || st.Positions == nil || st.Positions.WindowsDone || len(st.Positions.Fallback) != 0 {
			t.Fatalf("chat g state during unfinished anchor search: %+v pos=%+v", st, st.Positions)
		}
		if q.Cursor == "resume-1" {
			return history.HistoryAnchors{More: true, Next: "resume-2"}, nil, true
		}
		return history.HistoryAnchors{}, nil, true
	}

	runStart := ht.clock.Now()
	ht.run()

	if len(pageTimes) != 1 {
		t.Fatalf("expected exactly 1 local positional page for chat g (no busy-spin, no reread), got %d: %+v", len(pageTimes), pageQueries)
	}
	if pageQueries[0].Around != "240" || pageQueries[0].Before != "" || pageQueries[0].After != "" {
		t.Fatalf("expected strictly positional Around=240 query, got %+v", pageQueries[0])
	}
	if pageLimits[0] != historyLocalPageLimit {
		t.Fatalf("local page limit = %d, want %d", pageLimits[0], historyLocalPageLimit)
	}
	if elapsed := pageTimes[0].Sub(runStart); elapsed > 2*time.Second {
		t.Fatalf("pre-cached personal chat took %v, expected < 2s on localPacer", elapsed)
	}
	if len(anchorTimes) != 2 {
		t.Fatalf("expected 2 anchor calls, got %d", len(anchorTimes))
	}
	if firstAnchor := anchorTimes[0].Sub(runStart); firstAnchor < 2*time.Second {
		t.Fatalf("first anchor call ran after %v, want careful >= 2s", firstAnchor)
	}
	if gap := anchorTimes[1].Sub(anchorTimes[0]); gap < 2*time.Second {
		t.Fatalf("anchor gap = %v, want careful >= 2s", gap)
	}
	for i, lim := range anchorLimits {
		if lim != historyPageLimit {
			t.Fatalf("anchor call %d limit = %d, want remote default %d", i, lim, historyPageLimit)
		}
	}
	if src.most.Load() != 1 {
		t.Fatalf("max in-flight calls = %d, want 1", src.most.Load())
	}
	// Never degraded to whole: only [235, 245] kept.
	if got := ht.kept("g"); !slices.Equal(got, span(235, 245)) {
		t.Fatalf("kept = %v, want only anchor window %v", got, span(235, 245))
	}
	if st := ht.state("g"); st.State != history.HistoryDone || st.Positions == nil || !st.Positions.WindowsDone {
		t.Fatalf("final state of chat g = %+v pos=%+v, want done with WindowsDone", st, st.Positions)
	}
	if st := readStatus(ht.data)[testSource]; st.State != "done" || st.Pace == nil || st.LocalPace == nil {
		t.Fatalf("final source status = %+v", st)
	}
}

// Discovering an older anchor for a personal chat whose newer window was already read merges the new anchor
// idempotently without re-reading the already covered window — both live within the same run and across a restart.
func TestIncrementalPersonalLiveFeedAndRestartNoReread(t *testing.T) {
	for _, mode := range []string{"same_run_live_feed", "restart_recovery_no_reread"} {
		t.Run(mode, func(t *testing.T) {
			const total = 320
			msgs := historyConv("g", total, recentStart(total, time.Minute), time.Minute, 50, 250)
			src := &fakeHistory{
				info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
				chats: []history.HistoryChat{{ID: "g", Kind: "group"}},
				convs: map[string][]history.SourceMessage{"g": msgs},
			}

			ht := newHistoryTest(t, src)
			ht.cfg.Sources[0].Profile = historyProfileCareful
			ht.cfg.Sources[0].PageLimit = 0
			noQuiet := history.KBRange{0, 0}
			ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
			ht.selection(func(s *testSelection) {
				days := 3
				s.History = map[string]testHistorySelection{
					testSource: {
						BackDays: &days,
						Messages: historyMessages(t, intPtr(5), intPtr(0), false),
					},
				}
			})
			ht.plan(true, nil)

			cut, end := ht.e.CutoffFor(3), ht.clock.Now()
			writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
				Source: testSource,
				Since:  cut,
				Done:   false,
				Years: []historyAnchorYear{{
					Year:    end.Year(),
					Since:   cut,
					Until:   end,
					Hits:    1,
					Periods: []historyAnchorPeriod{{Since: cut, Until: end, Cursor: "p1", Hits: 1}},
				}},
				Anchors: []history.HistoryAnchor{
					{Chat: "g", Position: "250", Mine: true, At: msgs[250].At},
				},
			})

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var arounds []string
			src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
				if q.Chat == "g" {
					arounds = append(arounds, q.Around)
				}
				return history.HistoryPage{}, nil, false
			}
			src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
				switch q.Cursor {
				case "p1":
					if st := ht.state("g"); st.State != history.HistoryRunning || st.Positions == nil || st.Positions.WindowsDone {
						t.Fatalf("before p1: chat g state=%+v pos=%+v", st, st.Positions)
					}
					older := history.HistoryAnchor{Chat: "g", Position: "50", Mine: true, At: msgs[50].At}
					if mode == "restart_recovery_no_reread" {
						// Cancel right after this anchor page is persisted so the next run resumes with both
						// anchors in cache and [245, 255] already covered in chat g's checkpoint.
						cancel()
					}
					return history.HistoryAnchors{Anchors: []history.HistoryAnchor{older}, More: true, Next: "p2"}, nil, true
				case "p2":
					// In same_run_live_feed, localPacer must already have consumed the live-fed anchor 50
					// before remote careful p2 arrives, while still keeping chat g in HistoryRunning.
					if mode == "same_run_live_feed" {
						st := ht.state("g")
						if st.State != history.HistoryRunning || st.Positions == nil || st.Positions.WindowsDone {
							t.Fatalf("at p2: chat g state=%+v pos=%+v", st, st.Positions)
						}
						if !slices.Equal(arounds, []string{"250", "50"}) {
							t.Fatalf("expected live feed to read 250 then 50 before p2, got %v", arounds)
						}
					}
					return history.HistoryAnchors{}, nil, true
				default:
					t.Fatalf("unexpected anchor cursor %q", q.Cursor)
					return history.HistoryAnchors{}, nil, true
				}
			}

			if mode == "restart_recovery_no_reread" {
				if err := ht.d.runOnce(ctx); !errors.Is(err, context.Canceled) {
					t.Fatalf("first run: got %v, want context.Canceled", err)
				}
				st := ht.state("g")
				if (st.State != history.HistoryRunning && st.State != history.HistoryPaused) || st.Finished() ||
					st.Positions == nil || st.Positions.WindowsDone ||
					!historyCovered(st.Positions.Have, 250) || historyCovered(st.Positions.Have, 50) {
					t.Fatalf("checkpoint before restart: state=%+v pos=%+v", st, st.Positions)
				}
				cache, err := loadHistoryAnchors(ht.data, testSource)
				if err != nil || cache.Done || len(cache.Anchors) != 2 {
					t.Fatalf("anchor cache before restart: %+v err=%v", cache, err)
				}
				// Fresh process restart.
				ht.d.instance = "test-2"
				ht.d.remotePacer, ht.d.localPacer = nil, nil
				ht.run()
			} else {
				ht.run()
			}

			// Anchor 250 must never be re-read after anchor 50 is merged.
			if !slices.Equal(arounds, []string{"250", "50"}) {
				t.Fatalf("around queries = %v, want [250 50] with zero rereads", arounds)
			}
			wantKept := append(span(45, 55), span(245, 255)...)
			if got := ht.kept("g"); !slices.Equal(got, wantKept) {
				t.Fatalf("kept = %v, want %v", got, wantKept)
			}
			if st := ht.state("g"); st.State != history.HistoryDone || st.Positions == nil || !st.Positions.WindowsDone {
				t.Fatalf("final state = %+v pos=%+v", st, st.Positions)
			}
		})
	}
}

// A personal chat with zero anchors so far must not be queried or prematurely marked HistoryDone while
// !anchors.Done; once anchors.Done becomes true it converges cleanly to HistoryDone with zero page calls.
func TestIncrementalPersonalAnchorlessChatStaysRunningUntilSearchDone(t *testing.T) {
	msgs1 := historyConv("g1", 80, recentStart(80, time.Minute), time.Minute, 40)
	msgs2 := historyConv("g2", 80, recentStart(80, time.Minute), time.Minute)
	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
		chats: []history.HistoryChat{{ID: "g1", Kind: "group"}, {ID: "g2", Kind: "group"}},
		convs: map[string][]history.SourceMessage{"g1": msgs1, "g2": msgs2},
	}

	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].Profile = historyProfileCareful
	noQuiet := history.KBRange{0, 0}
	ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
	ht.selection(func(s *testSelection) {
		days := 3
		s.History = map[string]testHistorySelection{
			testSource: {
				BackDays: &days,
				Messages: historyMessages(t, intPtr(3), intPtr(0), false),
			},
		}
	})
	ht.plan(true, nil)

	cut, end := ht.e.CutoffFor(3), ht.clock.Now()
	writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
		Source: testSource,
		Since:  cut,
		Done:   false,
		Years: []historyAnchorYear{{
			Year:    end.Year(),
			Since:   cut,
			Until:   end,
			Hits:    1,
			Periods: []historyAnchorPeriod{{Since: cut, Until: end, Cursor: "p1", Hits: 1}},
		}},
		Anchors: []history.HistoryAnchor{
			{Chat: "g1", Position: "40", Mine: true, At: msgs1[40].At},
		},
	})

	src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		if st2 := ht.state("g2"); st2.State == history.HistoryDone {
			t.Fatalf("anchorless chat g2 was marked done before search completed: %+v", st2)
		}
		if st1 := ht.state("g1"); st1.State != history.HistoryRunning {
			t.Fatalf("chat g1 state during search = %+v, want running", st1)
		}
		if q.Cursor == "p1" {
			return history.HistoryAnchors{More: true, Next: "p2"}, nil, true
		}
		return history.HistoryAnchors{}, nil, true
	}

	ht.run()

	if src.count("page g1") != 1 || src.count("page g2") != 0 {
		t.Fatalf("unexpected page counts: calls=%v", src.calls)
	}
	if st1 := ht.state("g1"); st1.State != history.HistoryDone || !slices.Equal(ht.kept("g1"), span(37, 43)) {
		t.Fatalf("chat g1 final state=%+v kept=%v", st1, ht.kept("g1"))
	}
	if st2 := ht.state("g2"); st2.State != history.HistoryDone || len(ht.kept("g2")) != 0 {
		t.Fatalf("chat g2 final state=%+v kept=%v", st2, ht.kept("g2"))
	}
}

// Non-numeric anchor positions cannot use positional window reads; they must stay out of incremental scheduling
// while !anchors.Done and fall back cleanly to AnchorFilter once anchors.Done becomes true.
func TestIncrementalPersonalNonNumericPositionsWaitForSearchDone(t *testing.T) {
	numMsgs := historyConv("gnum", 60, recentStart(60, time.Minute), time.Minute, 30)
	opMsgs := historyConv("gop", 12, recentStart(12, time.Minute), time.Minute, 5)
	for i := range opMsgs {
		opMsgs[i].Position = "opaque-" + opMsgs[i].Position
	}
	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
		chats: []history.HistoryChat{{ID: "gnum", Kind: "group"}, {ID: "gop", Kind: "group"}},
		convs: map[string][]history.SourceMessage{"gnum": numMsgs, "gop": opMsgs},
	}

	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].Profile = historyProfileCareful
	noQuiet := history.KBRange{0, 0}
	ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
	ht.selection(func(s *testSelection) {
		days := 3
		s.History = map[string]testHistorySelection{
			testSource: {
				BackDays: &days,
				Messages: historyMessages(t, intPtr(2), intPtr(0), false),
			},
		}
	})
	ht.plan(true, nil)

	cut, end := ht.e.CutoffFor(3), ht.clock.Now()
	writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
		Source: testSource,
		Since:  cut,
		Done:   false,
		Years: []historyAnchorYear{{
			Year:    end.Year(),
			Since:   cut,
			Until:   end,
			Hits:    2,
			Periods: []historyAnchorPeriod{{Since: cut, Until: end, Cursor: "p1", Hits: 2}},
		}},
		Anchors: []history.HistoryAnchor{
			{Chat: "gnum", Position: "30", Mine: true, At: numMsgs[30].At},
			{Chat: "gop", Position: "opaque-5", Mine: true, At: opMsgs[5].At},
		},
	})

	src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
		if q.Chat == "gop" {
			cache, err := loadHistoryAnchors(ht.data, testSource)
			if err != nil || !cache.Done {
				t.Fatalf("non-numeric chat gop read before anchors.Done: q=%+v err=%v", q, err)
			}
		}
		return history.HistoryPage{}, nil, false
	}
	src.anchorHook = func(_ history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		if stNum := ht.state("gnum"); stNum.State != history.HistoryRunning || stNum.Positions == nil {
			t.Fatalf("numeric chat gnum did not run incrementally: %+v", stNum)
		}
		if stOp := ht.state("gop"); stOp.State == history.HistoryDone || stOp.Filter != nil || stOp.Positions != nil {
			t.Fatalf("non-numeric chat gop touched before anchors.Done: %+v", stOp)
		}
		return history.HistoryAnchors{}, nil, true
	}

	ht.run()

	if stNum := ht.state("gnum"); stNum.State != history.HistoryDone || !slices.Equal(ht.kept("gnum"), span(28, 32)) {
		t.Fatalf("gnum final state=%+v kept=%v", stNum, ht.kept("gnum"))
	}
	if stOp := ht.state("gop"); stOp.State != history.HistoryDone || stOp.Filter == nil || stOp.Positions != nil || !slices.Equal(ht.kept("gop"), span(3, 7)) {
		t.Fatalf("gop final state=%+v kept=%v", stOp, ht.kept("gop"))
	}
}

// A personal chat deferred with local_gap during incremental scheduling stays deferred even if later anchor
// pages discover more anchors for it in the same run; switching fill mode releases it and merges all anchors.
func TestIncrementalPersonalDeferredLocalGapDoesNotLoopOrPrematurelyFinish(t *testing.T) {
	const total = 320
	msgs := historyConv("g", total, recentStart(total, time.Minute), time.Minute, 50, 250)
	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
		chats: []history.HistoryChat{{ID: "g", Kind: "group"}},
		convs: map[string][]history.SourceMessage{"g": msgs},
	}

	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].Profile = historyProfileCareful
	noQuiet := history.KBRange{0, 0}
	ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
	ht.selection(func(s *testSelection) {
		days := 3
		s.History = map[string]testHistorySelection{
			testSource: {
				BackDays: &days,
				Messages: historyMessages(t, intPtr(5), intPtr(0), false),
			},
		}
	})
	ht.plan(true, nil)

	cut, end := ht.e.CutoffFor(3), ht.clock.Now()
	writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
		Source: testSource,
		Since:  cut,
		Done:   false,
		Years: []historyAnchorYear{{
			Year:    end.Year(),
			Since:   cut,
			Until:   end,
			Hits:    1,
			Periods: []historyAnchorPeriod{{Since: cut, Until: end, Cursor: "p1", Hits: 1}},
		}},
		Anchors: []history.HistoryAnchor{
			{Chat: "g", Position: "250", Mine: true, At: msgs[250].At},
		},
	})

	src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
		if q.Chat == "g" && src.info.HistoryFill == "local" {
			return history.HistoryPage{Deferred: true, DeferredReason: "local_gap"}, nil, true
		}
		return history.HistoryPage{}, nil, false
	}
	src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		if q.Cursor == "p1" {
			older := history.HistoryAnchor{Chat: "g", Position: "50", Mine: true, At: msgs[50].At}
			return history.HistoryAnchors{Anchors: []history.HistoryAnchor{older}, More: true, Next: "p2"}, nil, true
		}
		return history.HistoryAnchors{}, nil, true
	}

	ht.run()

	if src.count("page g") != 1 {
		t.Fatalf("deferred chat g was retried during search: calls=%v", src.calls)
	}
	if st := ht.state("g"); st.State != history.HistoryDeferred || st.DeferredReason != "local_gap" || st.DeferredFill != "local" {
		t.Fatalf("chat g state after local_gap = %+v", st)
	}
	if st := readStatus(ht.data)[testSource]; st.State != "deferred" {
		t.Fatalf("source status = %+v, want deferred", st)
	}

	// Switching fill to ephemeral releases chat g and merges both pre-cached (250) and newly found (50) anchors.
	src.info.HistoryFill = "ephemeral"
	ht.run()

	wantKept := append(span(45, 55), span(245, 255)...)
	if got := ht.kept("g"); !slices.Equal(got, wantKept) {
		t.Fatalf("kept after release = %v, want %v", got, wantKept)
	}
	if st := ht.state("g"); st.State != history.HistoryDone {
		t.Fatalf("chat g state after release = %+v, want done", st)
	}
}

// A bot mention anchor dropped during incremental scheduling must not be re-inserted by subsequent syncPositions
// calls within the same run, must stay HistoryRunning until anchors.Done, and must converge cleanly to HistoryDone.
func TestIncrementalPersonalDroppedBotMentionDoesNotResurrect(t *testing.T) {
	msgs := historyConv("g", 160, recentStart(160, time.Minute), time.Minute)
	msgs[100].Mentioned = true
	msgs[100].SenderType = "bot"
	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
		chats: []history.HistoryChat{{ID: "g", Kind: "group"}},
		convs: map[string][]history.SourceMessage{"g": msgs},
	}

	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].Profile = historyProfileCareful
	noQuiet := history.KBRange{0, 0}
	ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
	ht.selection(func(s *testSelection) {
		days := 3
		mr := historyMessages(t, intPtr(5), intPtr(5), false)
		r := mr.Rules["mentions"]
		r.IgnoreBotSenders = boolPtr(true)
		mr.Rules["mentions"] = r
		s.History = map[string]testHistorySelection{testSource: {BackDays: &days, Messages: mr}}
	})
	ht.plan(true, nil)

	cut, end := ht.e.CutoffFor(3), ht.clock.Now()
	writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
		Source: testSource,
		Since:  cut,
		Done:   false,
		Years: []historyAnchorYear{{
			Year:    end.Year(),
			Since:   cut,
			Until:   end,
			Hits:    1,
			Periods: []historyAnchorPeriod{{Since: cut, Until: end, Cursor: "p1", Hits: 1}},
		}},
		Anchors: []history.HistoryAnchor{
			{Chat: "g", Position: "100", Mention: true, At: msgs[100].At},
		},
	})

	src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		if st := ht.state("g"); st.State != history.HistoryRunning || st.Positions == nil || len(st.Positions.Anchors) != 0 {
			t.Fatalf("after dropping bot mention during search: state=%+v pos=%+v", st, st.Positions)
		}
		if q.Cursor == "p1" {
			return history.HistoryAnchors{More: true, Next: "p2"}, nil, true
		}
		return history.HistoryAnchors{}, nil, true
	}

	ht.run()

	if src.count("page g") != 1 {
		t.Fatalf("dropped bot mention was re-queried: calls=%v", src.calls)
	}
	if st := ht.state("g"); st.State != history.HistoryDone || len(ht.kept("g")) != 0 {
		t.Fatalf("final state=%+v kept=%v", st, ht.kept("g"))
	}
}

// B1-a: Bot and @all mention anchors dropped while !anchors.Done are persisted in PositionState.Dropped so
// a restart (fresh driver with empty in-memory droppedMentions) never resurrects or re-reads them.
func TestIncrementalPersonalDroppedBotMentionSurvivesRestart(t *testing.T) {
	msgs := historyConv("g", 160, recentStart(160, time.Minute), time.Minute)
	msgs[100].Mentioned = true
	msgs[100].SenderType = "bot"
	msgs[110].MentionedAll = true
	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
		chats: []history.HistoryChat{{ID: "g", Kind: "group"}},
		convs: map[string][]history.SourceMessage{"g": msgs},
	}

	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].Profile = historyProfileCareful
	ht.cfg.Sources[0].PageLimit = 0
	noQuiet := history.KBRange{0, 0}
	ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
	ht.selection(func(s *testSelection) {
		days := 3
		mr := historyMessages(t, intPtr(5), intPtr(5), false)
		r := mr.Rules["mentions"]
		r.IgnoreBotSenders = boolPtr(true)
		r.IncludeAll = boolPtr(false)
		mr.Rules["mentions"] = r
		s.History = map[string]testHistorySelection{testSource: {BackDays: &days, Messages: mr}}
	})
	ht.plan(true, nil)

	cut, end := ht.e.CutoffFor(3), ht.clock.Now()
	writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
		Source: testSource,
		Since:  cut,
		Done:   false,
		Years: []historyAnchorYear{{
			Year:    end.Year(),
			Since:   cut,
			Until:   end,
			Hits:    2,
			Periods: []historyAnchorPeriod{{Since: cut, Until: end, Cursor: "p1", Hits: 2}},
		}},
		Anchors: []history.HistoryAnchor{
			{Chat: "g", Position: "100", Mention: true, At: msgs[100].At},
			{Chat: "g", Position: "110", Mention: true, At: msgs[110].At},
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		if q.Cursor == "p1" {
			cancel()
			return history.HistoryAnchors{More: true, Next: "p2"}, nil, true
		}
		return history.HistoryAnchors{}, nil, true
	}

	if err := ht.d.runOnce(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("first run: got %v, want context.Canceled", err)
	}
	pagesAfterRun1 := src.count("page g")
	if pagesAfterRun1 != 1 {
		t.Fatalf("pages after run 1 = %d, want 1", pagesAfterRun1)
	}
	st := ht.state("g")
	if st.State != history.HistoryRunning || st.Positions == nil || len(st.Positions.Anchors) != 0 ||
		!slices.Equal(st.Positions.Dropped, []int64{100, 110}) {
		t.Fatalf("checkpoint before restart: state=%+v pos=%+v", st, st.Positions)
	}

	// Fresh process restart with empty in-memory droppedMentions: must not resurrect or re-read 100 or 110.
	ht.d.instance = "test-2"
	ht.d.remotePacer, ht.d.localPacer = nil, nil
	ht.run()

	if src.count("page g") != pagesAfterRun1 {
		t.Fatalf("dropped mentions were resurrected after restart: pages=%d want %d (calls=%v)", src.count("page g"), pagesAfterRun1, src.calls)
	}
	if st := ht.state("g"); st.State != history.HistoryDone || len(ht.kept("g")) != 0 ||
		!slices.Equal(st.Positions.Dropped, []int64{100, 110}) {
		t.Fatalf("final state=%+v pos=%+v kept=%v", st, st.Positions, ht.kept("g"))
	}
}

// B1-b: A checkpoint mid-way through its final uncovered Fallback year (WindowsDone=true, Year!=0, Fallback=nil)
// with a previously dropped mention neither resurrects that mention on restart nor marks HistoryDone early
// (even if WindowsDone is reopened and re-closed while Year!=0).
func TestIncrementalPersonalFallbackYearNotPrematurelyDoneOnRestartWithDroppedMention(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	prevYear := now.Year() - 1
	// Build a conversation spanning prevYear and current year: one real owner message in prevYear (pos 20)
	// and a bot mention in current year (pos 100).
	start := time.Date(prevYear, 6, 1, 8, 0, 0, 0, time.UTC)
	msgs := historyConv("g", 120, start, 24*time.Hour)
	for i := 0; i < 60; i++ {
		msgs[i].At = time.Date(prevYear, 6, 1, 8, 0, 0, 0, time.UTC).Add(time.Duration(i) * 24 * time.Hour)
	}
	for i := 60; i < 120; i++ {
		msgs[i].At = time.Date(now.Year(), 2, 1, 8, 0, 0, 0, time.UTC).Add(time.Duration(i-60) * 24 * time.Hour)
	}
	msgs[20].Mine = true
	msgs[100].Mentioned = true
	msgs[100].SenderType = "bot"

	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true},
		chats: []history.HistoryChat{{ID: "g", Kind: "group"}},
		convs: map[string][]history.SourceMessage{"g": msgs},
	}

	ht := newHistoryTest(t, src)
	ht.clock.t = now
	ht.selection(func(s *testSelection) {
		days := 730
		mr := historyMessages(t, intPtr(2), intPtr(2), false)
		r := mr.Rules["mentions"]
		r.IgnoreBotSenders = boolPtr(true)
		mr.Rules["mentions"] = r
		s.History = map[string]testHistorySelection{testSource: {BackDays: &days, Messages: mr}}
	})
	p := ht.plan(true, nil)
	sel := ht.e.Selection()
	chat := *chatOf(p, "g")
	need := Need(sel, testSource, chat)
	w := historyWork{chat: chat, id: archiveID(testSource, "g"), need: need}

	// Completed anchor cache carrying the dropped bot mention at 100 and uncovered prevYear.
	cut := ht.e.CutoffFor(730)
	writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
		Source: testSource,
		Since:  cut,
		Done:   true,
		Years: []historyAnchorYear{
			{Year: now.Year(), Since: time.Date(now.Year(), 1, 1, 0, 0, 0, 0, time.UTC), Until: now, Done: true, Hits: 1},
			{Year: prevYear, Since: cut, Until: time.Date(prevYear, 12, 31, 23, 59, 59, 0, time.UTC), Done: true, Hits: 0},
		},
		Anchors: []history.HistoryAnchor{
			{Chat: "g", Position: "100", Mention: true, At: msgs[100].At},
		},
	})

	// Seed checkpoint mid-way through the final fallback year (Year=prevYear, Fallback=nil, Dropped=[100]).
	// Also test the direct window-completion guard (WindowsDone=false with Year!=0 and Fallback=nil) first.
	midFallback := history.HistoryState{
		Connector: testSource,
		SourceID:  "g",
		Source:    testSource,
		Mode:      history.HistoryAnchorMode,
		State:     history.HistoryRunning,
		Cursor:    "40",
		Filter:    &history.AnchorFilterState{},
		Plan:      &need,
		Positions: &history.PositionState{
			Dropped:     []int64{100},
			WindowsDone: false,
			Year:        prevYear,
			Start:       msgs[0].At,
			Probed:      true,
		},
	}
	ht.d.source = testSource
	ht.d.info = src.info
	ht.d.remotePacer = newHistoryPacer(PaceFor(ht.cfg.Sources[0]), ht.d.rng, time.UTC, ht.clock.Now(), time.Time{})
	done, err := ht.d.stepPositional(context.Background(), ht.e, w, &midFallback)
	if err != nil {
		t.Fatalf("stepPositional with active fallback Year: %v", err)
	}
	if done || midFallback.State != history.HistoryRunning || !midFallback.Positions.WindowsDone || midFallback.Positions.Year != prevYear {
		t.Fatalf("window completion prematurely finished active fallback year: done=%v state=%+v pos=%+v", done, midFallback, midFallback.Positions)
	}

	// Now run a fresh restart from that saved checkpoint (WindowsDone=true, Year=prevYear, Fallback=nil, Dropped=[100]).
	// Must never query Around="100" and must finish scanning prevYear to archive pos 20.
	ht.d.instance = "test-2"
	ht.d.remotePacer, ht.d.localPacer = nil, nil
	ht.run()

	for _, q := range src.queries {
		if q.Around == "100" {
			t.Fatalf("dropped bot mention 100 was resurrected during fallback resume: queries=%+v", src.queries)
		}
	}
	if got := ht.kept("g"); !slices.Equal(got, span(18, 22)) {
		t.Fatalf("fallback year messages lost or corrupted: kept=%v want %v", got, span(18, 22))
	}
	if st := ht.state("g"); st.State != history.HistoryDone || st.Positions.Year != 0 || len(st.Positions.Fallback) != 0 {
		t.Fatalf("final fallback state = %+v pos=%+v", st, st.Positions)
	}
}

// B2: When an approved personal chat answers Unreadable (or RPC not_found) while !anchors.Done, the driver
// must NOT invoke refreshAnchorHits with partial anchors or mark the terminal HistoryUnreadable state. It
// holds the chat out of the active queue as HistoryRunning until anchors.Done, then finishSearch converges it
// with all searched years so older-year hits are never lost.
func TestIncrementalPersonalUnreadableWaitsForAllAnchorYears(t *testing.T) {
	for _, mode := range []string{"page_unreadable", "rpc_not_found"} {
		t.Run(mode, func(t *testing.T) {
			const total = 320
			msgs := historyConv("g", total, recentStart(total, time.Minute), time.Minute, 50, 250)
			olderMsg := msgs[50]
			newerMsg := msgs[250]
			src := &fakeHistory{
				info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
				chats: []history.HistoryChat{{ID: "g", Kind: "group"}},
				convs: map[string][]history.SourceMessage{}, // intentionally unreadable
			}

			ht := newHistoryTest(t, src)
			ht.cfg.Sources[0].Profile = historyProfileCareful
			ht.cfg.Sources[0].PageLimit = 0
			noQuiet := history.KBRange{0, 0}
			ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
			ht.selection(func(s *testSelection) {
				days := 3
				s.History = map[string]testHistorySelection{
					testSource: {
						BackDays: &days,
						Messages: historyMessages(t, intPtr(5), intPtr(0), false),
					},
				}
			})
			ht.plan(true, nil)

			cut, end := ht.e.CutoffFor(3), ht.clock.Now()
			writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
				Source: testSource,
				Since:  cut,
				Done:   false,
				Years: []historyAnchorYear{{
					Year:    end.Year(),
					Since:   cut,
					Until:   end,
					Hits:    1,
					Periods: []historyAnchorPeriod{{Since: cut, Until: end, Cursor: "p1", Hits: 1}},
				}},
				Anchors: []history.HistoryAnchor{
					{Chat: "g", Position: "250", Mine: true, At: newerMsg.At, Message: &newerMsg},
				},
			})

			pageCalls := 0
			scopedRefreshes := 0
			src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
				if q.Chat == "g" {
					pageCalls++
					if mode == "rpc_not_found" {
						return history.HistoryPage{}, &testWireError{Code: "not_found"}, true
					}
					return history.HistoryPage{Unreadable: true}, nil, true
				}
				return history.HistoryPage{}, nil, false
			}
			src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
				if q.Chat == "g" {
					scopedRefreshes++
					cache, err := loadHistoryAnchors(ht.data, testSource)
					if err != nil || !cache.Done {
						t.Fatalf("refreshAnchorHits called before anchors.Done: q=%+v err=%v", q, err)
					}
					// Scoped refresh must cover both older (50) and newer (250) anchor timestamps.
					if q.Since.After(olderMsg.At) || q.Until.Before(newerMsg.At) {
						t.Fatalf("refreshAnchorHits window [%v, %v] missed full anchor span [%v, %v]", q.Since, q.Until, olderMsg.At, newerMsg.At)
					}
					return history.HistoryAnchors{Anchors: []history.HistoryAnchor{
						{Chat: "g", Position: "50", Mine: true, At: olderMsg.At, Message: &olderMsg},
						{Chat: "g", Position: "250", Mine: true, At: newerMsg.At, Message: &newerMsg},
					}}, nil, true
				}
				switch q.Cursor {
				case "p1":
					if st := ht.state("g"); st.State != history.HistoryRunning || st.Finished() {
						t.Fatalf("at p1: unreadable chat transitioned early: %+v", st)
					}
					if scopedRefreshes != 0 {
						t.Fatalf("at p1: refreshAnchorHits ran before search completed")
					}
					older := history.HistoryAnchor{Chat: "g", Position: "50", Mine: true, At: olderMsg.At, Message: &olderMsg}
					return history.HistoryAnchors{Anchors: []history.HistoryAnchor{older}, More: true, Next: "p2"}, nil, true
				case "p2":
					// Chat g must NOT be re-enqueued after p1 discovered pos 50 while search is still running.
					if pageCalls != 1 {
						t.Fatalf("at p2: unreadable chat was re-queried during search: pageCalls=%d", pageCalls)
					}
					if st := ht.state("g"); st.State != history.HistoryRunning || st.Finished() {
						t.Fatalf("at p2: unreadable chat transitioned early: %+v", st)
					}
					return history.HistoryAnchors{}, nil, true
				default:
					t.Fatalf("unexpected anchor cursor %q", q.Cursor)
					return history.HistoryAnchors{}, nil, true
				}
			}

			ht.run()

			if st := ht.state("g"); st.State != history.HistoryUnreadable {
				t.Fatalf("final state = %+v, want unreadable", st)
			}
			if mode == "page_unreadable" {
				if scopedRefreshes != 1 {
					t.Fatalf("scoped refreshes = %d, want 1", scopedRefreshes)
				}
				if got := ht.kept("g"); !slices.Equal(got, []int{50, 250}) {
					t.Fatalf("kept = %v, want both [50 250] from full post-search refresh", got)
				}
			} else if scopedRefreshes != 0 {
				t.Fatalf("rpc_not_found unexpectedly ran refreshAnchorHits: %d", scopedRefreshes)
			}
		})
	}
}
