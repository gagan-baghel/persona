package kbhistory

import (
	"context"
	"encoding/json"
	"errors"
	mrand "math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

// Under fill="local" with profile="careful", archive.history pages run on the accelerated localPacer (0.08-0.22 s,
// default page limit 200) while history.anchors strictly stays on remotePacer (careful: >= 2 s, default page limit
// 50) with single in-flight concurrency preserved.
func TestHistoryDualPacerLocalHistoryWithCarefulAnchors(t *testing.T) {
	const total = 850
	start := recentStart(total, time.Minute)
	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
		chats: []history.HistoryChat{{ID: "a", Kind: "dm"}, {ID: "g", Kind: "group"}},
		convs: map[string][]history.SourceMessage{
			"a": historyConv("a", total, start, time.Minute),
			"g": historyConv("g", 11, recentStart(11, time.Minute), time.Minute),
		},
	}
	src.convs["g"][5].Mentioned = true

	var pageTimes []time.Time
	var pageLimits []int
	var anchorTimes []time.Time
	var anchorLimits []int

	src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
		if q.Chat == "a" {
			pageTimes = append(pageTimes, src.clock.Now())
			pageLimits = append(pageLimits, q.Limit)
		}
		return history.HistoryPage{}, nil, false
	}
	src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
		anchorTimes = append(anchorTimes, src.clock.Now())
		anchorLimits = append(anchorLimits, q.Limit)
		switch q.Cursor {
		case "":
			hit := history.HistoryAnchor{Chat: "g", Position: "5", Mention: true, At: src.convs["g"][5].At}
			return history.HistoryAnchors{Anchors: []history.HistoryAnchor{hit}, More: true, Next: "p2"}, nil, true
		case "p2":
			return history.HistoryAnchors{More: true, Next: "p3"}, nil, true
		case "p3":
			return history.HistoryAnchors{}, nil, true
		default:
			t.Fatalf("unexpected anchor cursor %q", q.Cursor)
			return history.HistoryAnchors{}, nil, true
		}
	}

	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].Profile = historyProfileCareful
	ht.cfg.Sources[0].PageLimit = 0 // use track defaults: 200 local, 50 remote
	noQuiet := history.KBRange{0, 0}
	ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
	ht.selection(func(s *testSelection) {
		days := 3
		s.History = map[string]testHistorySelection{testSource: {BackDays: &days}}
	})
	ht.plan(true, nil)
	cut, end := ht.e.CutoffFor(3), ht.clock.Now()
	writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
		Source: testSource, Since: cut,
		Years: []historyAnchorYear{{Year: end.Year(), Since: cut, Until: end,
			Periods: []historyAnchorPeriod{{Since: cut, Until: end}}}},
	})

	runStart := ht.clock.Now()
	ht.run()

	if len(pageTimes) < 4 {
		t.Fatalf("expected at least 4 local pages for chat a, got %d", len(pageTimes))
	}
	if len(anchorTimes) != 3 {
		t.Fatalf("expected 3 anchor calls, got %d", len(anchorTimes))
	}
	if src.most.Load() != 1 {
		t.Fatalf("max in-flight calls = %d, want 1", src.most.Load())
	}
	for i, lim := range pageLimits {
		if lim != historyLocalPageLimit {
			t.Fatalf("local page %d limit = %d, want %d", i, lim, historyLocalPageLimit)
		}
	}
	for i, lim := range anchorLimits {
		if lim != historyPageLimit {
			t.Fatalf("anchor call %d limit = %d, want %d", i, lim, historyPageLimit)
		}
	}
	// All local pages of chat a must finish at local speed (0.08-0.22 s each), before the first careful anchor call
	// (2-6 s) even becomes due.
	if elapsed := pageTimes[len(pageTimes)-1].Sub(runStart); elapsed > 2*time.Second {
		t.Fatalf("local history pages took %v, expected < 2s on localPacer", elapsed)
	}
	for i := 1; i < len(pageTimes); i++ {
		if gap := pageTimes[i].Sub(pageTimes[i-1]); gap < 80*time.Millisecond || gap > 250*time.Millisecond {
			t.Fatalf("local page gap %d = %v, want within [80ms, 250ms]", i, gap)
		}
	}
	// Every anchor call must strictly honor careful pacing (>= 2 s from start and between calls).
	if firstAnchor := anchorTimes[0].Sub(runStart); firstAnchor < 2*time.Second {
		t.Fatalf("first anchor call ran after %v, want careful >= 2s", firstAnchor)
	}
	for i := 1; i < len(anchorTimes); i++ {
		if gap := anchorTimes[i].Sub(anchorTimes[i-1]); gap < 2*time.Second {
			t.Fatalf("anchor gap %d = %v, want careful >= 2s", i, gap)
		}
	}
	st := readStatus(ht.data)[testSource]
	if st.State != "done" || st.Pace == nil || st.LocalPace == nil {
		t.Fatalf("expected done with both Pace and LocalPace persisted: %+v", st)
	}
}

// A carried-over remote quiet period or long rest in an older status.json (without local_pace) must not block local
// archive.history reads, while history.anchors still waits out the full remote deadline.
func TestHistoryRemoteQuietAndRestDoNotBlockLocalHistory(t *testing.T) {
	for _, waiting := range []string{"quiet", "resting"} {
		t.Run(waiting, func(t *testing.T) {
			src := &fakeHistory{
				info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
				chats: []history.HistoryChat{{ID: "a", Kind: "dm"}, {ID: "g", Kind: "group"}},
				convs: map[string][]history.SourceMessage{
					"a": historyConv("a", 60, recentStart(60, time.Hour), time.Hour),
					"g": historyConv("g", 11, recentStart(11, time.Minute), time.Minute),
				},
			}
			src.convs["g"][5].Mentioned = true

			var localFinish time.Time
			var firstAnchor time.Time
			src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
				if q.Chat == "a" {
					localFinish = src.clock.Now()
				}
				return history.HistoryPage{}, nil, false
			}
			src.anchorHook = func(_ history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
				if firstAnchor.IsZero() {
					firstAnchor = src.clock.Now()
				}
				hit := history.HistoryAnchor{Chat: "g", Position: "5", Mention: true, At: src.convs["g"][5].At}
				return history.HistoryAnchors{Anchors: []history.HistoryAnchor{hit}}, nil, true
			}

			ht := newHistoryTest(t, src)
			ht.cfg.Sources[0].Profile = historyProfileCareful
			noQuiet := history.KBRange{0, 0}
			ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
			ht.selection(func(s *testSelection) {
				days := 3
				s.History = map[string]testHistorySelection{testSource: {BackDays: &days}}
			})
			ht.plan(true, nil)
			cut, end := ht.e.CutoffFor(3), ht.clock.Now()
			writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
				Source: testSource, Since: cut,
				Years: []historyAnchorYear{{Year: end.Year(), Since: cut, Until: end,
					Periods: []historyAnchorPeriod{{Since: cut, Until: end}}}},
			})

			// Write a legacy status.json without local_pace carrying a 2-hour remote quiet/resting window.
			runStart := ht.clock.Now()
			remoteUntil := runStart.Add(2 * time.Hour)
			legacy := map[string]any{
				testSource: map[string]any{
					"state": waiting,
					"until": remoteUntil,
					"pace": map[string]any{
						"not_before": remoteUntil,
						"waiting":    waiting,
						"mult":       1,
						"batch_left": 50,
					},
				},
			}
			raw, err := json.Marshal(legacy)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(historyStatusPath(ht.data), raw, 0o600); err != nil {
				t.Fatal(err)
			}

			ht.run()

			if localFinish.IsZero() || localFinish.Sub(runStart) > 5*time.Second {
				t.Fatalf("local history was blocked by remote %s: finished after %v", waiting, localFinish.Sub(runStart))
			}
			if firstAnchor.IsZero() || firstAnchor.Before(remoteUntil) {
				t.Fatalf("remote anchors ran at %v before carried-over %s ended at %v", firstAnchor, waiting, remoteUntil)
			}
			if st := ht.state("a"); st.State != history.HistoryDone {
				t.Fatalf("chat a state %+v", st)
			}
			if st := ht.state("g"); st.State != history.HistoryDone {
				t.Fatalf("chat g state %+v", st)
			}
		})
	}
}

// A source-level pause (e.g. retry_after) applies to both tracks and survives a restart even when fill is "local".
func TestHistorySourcePauseBlocksLocalAcrossRestart(t *testing.T) {
	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, HistoryFill: "local"},
		chats: []history.HistoryChat{{ID: "a", Kind: "dm"}},
		convs: map[string][]history.SourceMessage{"a": historyConv("a", 60, recentStart(60, time.Hour), time.Hour)},
	}
	var pausedAt, nextAt time.Time
	src.hook = func(k int, _ history.HistoryQuery) (history.HistoryPage, error, bool) {
		switch k {
		case 2:
			pausedAt = src.clock.Now()
			return history.HistoryPage{Pace: &history.Pace{RetryAfterMS: 3600_000}}, nil, true
		case 3:
			nextAt = src.clock.Now()
		}
		return history.HistoryPage{}, nil, false
	}
	src.pageCap = 10
	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].Profile = historyProfileCareful
	ht.plan(true, nil)
	ctx, cancel := context.WithCancel(context.Background())
	ht.d.sleep = func(ctx context.Context, d time.Duration) error {
		if !pausedAt.IsZero() && ht.clock.Now().Sub(pausedAt) > time.Minute {
			cancel()
		}
		return ht.clock.Sleep(ctx, d)
	}
	if err := ht.d.runOnce(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("first run: %v", err)
	}
	if src.count("page") != 2 {
		t.Fatalf("pages before restart = %d, want 2", src.count("page"))
	}

	// Restart in a new process: must wait out the full remaining retry_after pause before making another local call.
	ht.d.sleep, ht.d.instance = ht.clock.Sleep, "test-2"
	ht.d.remotePacer, ht.d.localPacer = nil, nil
	ht.run()
	if nextAt.Sub(pausedAt) < time.Hour {
		t.Fatalf("local call resumed after %v, want >= 1h retry_after", nextAt.Sub(pausedAt))
	}
	if got := len(ht.kept("a")); got != 60 {
		t.Fatalf("kept %d messages, want 60", got)
	}
}

// A legacy status.json carrying a source-level "paused" deadline (with no local_pace field) still blocks local reads.
func TestHistoryLegacySourcePauseBlocksLocalStart(t *testing.T) {
	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, HistoryFill: "local"},
		chats: []history.HistoryChat{{ID: "a", Kind: "dm"}},
		convs: map[string][]history.SourceMessage{"a": historyConv("a", 20, recentStart(20, time.Hour), time.Hour)},
	}
	var firstPage time.Time
	src.hook = func(_ int, _ history.HistoryQuery) (history.HistoryPage, error, bool) {
		if firstPage.IsZero() {
			firstPage = src.clock.Now()
		}
		return history.HistoryPage{}, nil, false
	}
	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].Profile = historyProfileCareful
	ht.plan(true, nil)
	runStart := ht.clock.Now()
	pauseUntil := runStart.Add(45 * time.Minute)
	changeStatus(ht.data, testSource, func(st *sourceStatus) {
		st.State = "paused"
		st.Until = pauseUntil
		st.Pace = &historyPaceState{NotBefore: pauseUntil, Waiting: "paused", Mult: 1, BatchLeft: 50}
		st.LocalPace = nil
	})
	ht.run()
	if firstPage.Before(pauseUntil) {
		t.Fatalf("first local page ran at %v before legacy source pause ended at %v", firstPage, pauseUntil)
	}
}

// Non-local modes (ephemeral or empty) strictly use remotePacer and never populate local_pace.
func TestHistoryNonLocalFillAlwaysUsesRemotePacer(t *testing.T) {
	for _, fill := range []string{"", "ephemeral"} {
		t.Run("fill="+fill, func(t *testing.T) {
			src := &fakeHistory{
				info:  history.ArchiveSource{ID: testSource, History: true, HistoryFill: fill},
				chats: []history.HistoryChat{{ID: "a", Kind: "dm"}},
				convs: map[string][]history.SourceMessage{"a": historyConv("a", 120, recentStart(120, time.Hour), time.Hour)},
			}
			var pageTimes []time.Time
			var limits []int
			src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
				pageTimes = append(pageTimes, src.clock.Now())
				limits = append(limits, q.Limit)
				return history.HistoryPage{}, nil, false
			}
			ht := newHistoryTest(t, src)
			ht.cfg.Sources[0].Profile = ""
			ht.cfg.Sources[0].PageLimit = 0
			noQuiet := history.KBRange{0, 0}
			ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
			ht.plan(true, nil)
			start := ht.clock.Now()
			ht.run()

			if len(pageTimes) < 2 {
				t.Fatalf("expected >= 2 pages, got %d", len(pageTimes))
			}
			if pageTimes[0].Sub(start) < 2*time.Second {
				t.Fatalf("first page waited %v, want careful >= 2s", pageTimes[0].Sub(start))
			}
			for i := 1; i < len(pageTimes); i++ {
				if gap := pageTimes[i].Sub(pageTimes[i-1]); gap < 2*time.Second {
					t.Fatalf("page gap %d = %v, want careful >= 2s", i, gap)
				}
			}
			for i, lim := range limits {
				if lim != historyPageLimit {
					t.Fatalf("page %d limit = %d, want remote default %d", i, lim, historyPageLimit)
				}
			}
			if st := readStatus(ht.data)[testSource]; st.LocalPace != nil {
				t.Fatalf("non-local run unexpectedly wrote LocalPace: %+v", st.LocalPace)
			}
		})
	}
}

// archive_media always uses remotePacer's image interval even while archive.history runs on localPacer.
func TestHistoryMediaAlwaysUsesRemotePacerUnderLocalFill(t *testing.T) {
	msgs := historyConv("a", 20, recentStart(20, time.Hour), time.Hour)
	msgs[5].Type, msgs[5].Media = "IMAGE", []string{"img-5"}
	msgs[6].Type, msgs[6].Media = "IMAGE", []string{"img-6"}
	var pageAt time.Time
	var mediaTimes []time.Time
	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, Media: true, HistoryFill: "local"},
		chats: []history.HistoryChat{{ID: "a", Kind: "dm"}},
		convs: map[string][]history.SourceMessage{"a": msgs},
	}
	src.hook = func(_ int, _ history.HistoryQuery) (history.HistoryPage, error, bool) {
		if pageAt.IsZero() {
			pageAt = src.clock.Now()
		}
		return history.HistoryPage{}, nil, false
	}
	src.media = func(_ string) (history.Media, error) {
		mediaTimes = append(mediaTimes, src.clock.Now())
		return history.Media{Mime: "image/png", Data: []byte("png")}, nil
	}
	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].Profile = historyProfileCareful
	noQuiet := history.KBRange{0, 0}
	ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
	ht.e.AttachmentDaysBySource = map[string]int{testSource: 3650}
	ht.plan(true, nil)
	start := ht.clock.Now()
	ht.run()

	if pageAt.Sub(start) > time.Second {
		t.Fatalf("local history page waited %v, want < 1s", pageAt.Sub(start))
	}
	if len(mediaTimes) != 2 {
		t.Fatalf("expected 2 media calls, got %d", len(mediaTimes))
	}
	// careful image_interval is 6-15 s.
	if gap := mediaTimes[0].Sub(pageAt); gap < 6*time.Second {
		t.Fatalf("first image download waited %v, want careful image interval >= 6s", gap)
	}
	if gap := mediaTimes[1].Sub(mediaTimes[0]); gap < 6*time.Second {
		t.Fatalf("second image download waited %v, want careful image interval >= 6s", gap)
	}
}

// Local pacer decouples slow-response backoff from remote profiles while preserving all safety invariants:
// 6 s local jitter never triggers a 30 m rest or STOP, >15 s local calls rest 30 s without writing STOP,
// source Pace.Stop, STOP file, local_pace persistence across restarts, kb_history_resume(slow=true),
// single in-flight concurrency, and isolation from remote anchors during a local slow rest.
func TestHistoryLocalPacerSafetyGates(t *testing.T) {
	t.Run("local_6s_jitter_never_rests_30m_or_stops", func(t *testing.T) {
		src := &fakeHistory{
			info:  history.ArchiveSource{ID: testSource, History: true, HistoryFill: "local"},
			took:  6 * time.Second,
			chats: []history.HistoryChat{{ID: "a", Kind: "dm"}},
			convs: map[string][]history.SourceMessage{"a": historyConv("a", 60, recentStart(60, time.Hour), time.Hour)},
		}
		src.pageCap = 10
		ht := newHistoryTest(t, src)
		ht.cfg.Sources[0].Profile = historyProfileCareful
		ht.plan(true, nil)
		start := ht.clock.Now()
		ht.run()
		if got := src.count("page"); got < 4 {
			t.Fatalf("pages = %d, want >= 4", got)
		}
		if src.most.Load() != 1 {
			t.Fatalf("max in-flight calls = %d, want 1", src.most.Load())
		}
		if elapsed := ht.clock.Now().Sub(start); elapsed >= 5*time.Minute {
			t.Fatalf("local 6s jitter triggered remote-length rest: elapsed %v", elapsed)
		}
		if stop, stopped := readStop(ht.e); stopped {
			t.Fatalf("unexpected STOP on local 6s jitter: %+v", stop)
		}
		st := readStatus(ht.data)[testSource]
		if st.State != "done" || st.LastSlow == nil || st.LastSlow.Code == "very_slow" {
			t.Fatalf("status after 6s local jitter: %+v", st)
		}
		if st.LocalPace == nil || st.LocalPace.Mult <= 1 {
			t.Fatalf("expected elevated LocalPace multiplier persisted: %+v", st.LocalPace)
		}
	})

	t.Run("local_very_slow_over_15s_backs_off_30s_without_stop", func(t *testing.T) {
		src := &fakeHistory{
			info:  history.ArchiveSource{ID: testSource, History: true, HistoryFill: "local"},
			took:  16 * time.Second,
			chats: []history.HistoryChat{{ID: "a", Kind: "dm"}},
			convs: map[string][]history.SourceMessage{"a": historyConv("a", 45, recentStart(45, time.Hour), time.Hour)},
		}
		src.pageCap = 10
		ht := newHistoryTest(t, src)
		ht.cfg.Sources[0].Profile = historyProfileCareful
		ht.plan(true, nil)
		start := ht.clock.Now()
		ht.run()
		if got := src.count("page"); got != 3 {
			t.Fatalf("pages = %d, want 3", got)
		}
		if src.most.Load() != 1 {
			t.Fatalf("max in-flight calls = %d, want 1", src.most.Load())
		}
		// Three 16 s calls with a 30 s rest after each stay well under 5 minutes and never trigger 30 m / STOP.
		elapsed := ht.clock.Now().Sub(start)
		if elapsed < 90*time.Second || elapsed >= 5*time.Minute {
			t.Fatalf("local >15s calls elapsed %v, want within [90s, 5m)", elapsed)
		}
		if stop, stopped := readStop(ht.e); stopped {
			t.Fatalf("unexpected STOP on repeated local >15s calls: %+v", stop)
		}
		st := readStatus(ht.data)[testSource]
		if st.State != "done" || st.LastSlow == nil || st.LastSlow.Code != "very_slow" {
			t.Fatalf("status after >15s local calls: %+v", st)
		}
		if st.LastSlow.Args["seconds"] != "30" || st.LastSlow.Args["minutes"] != "" {
			t.Fatalf("very_slow note args = %+v, want seconds=30 and no minutes", st.LastSlow.Args)
		}
		if txt := historyReasonText(testLanguage{}, st.LastSlow.historyReason); strings.Contains(txt, "{") || strings.Contains(txt, "0 minutes") {
			t.Fatalf("bad sub-minute reason text: %q", txt)
		}
		if st.LocalPace == nil || st.LocalPace.Mult <= 1 || !st.LocalPace.WatchUntil.IsZero() {
			t.Fatalf("unexpected LocalPace after >15s calls: %+v", st.LocalPace)
		}
	})

	t.Run("source_stop_and_disk_guard", func(t *testing.T) {
		src := &fakeHistory{
			info:  history.ArchiveSource{ID: testSource, History: true, HistoryFill: "local"},
			chats: []history.HistoryChat{{ID: "a", Kind: "dm"}},
			convs: map[string][]history.SourceMessage{"a": historyConv("a", 60, recentStart(60, time.Hour), time.Hour)},
		}
		src.hook = func(n int, _ history.HistoryQuery) (history.HistoryPage, error, bool) {
			if n == 1 {
				return history.HistoryPage{Pace: &history.Pace{Stop: true, Reason: "disk guard"}}, nil, true
			}
			return history.HistoryPage{}, nil, false
		}
		ht := newHistoryTest(t, src)
		ht.cfg.Sources[0].Profile = historyProfileCareful
		ht.plan(true, nil)
		ht.run()
		stop, stopped := readStop(ht.e)
		if !stopped || stop.Code != "source_stop" || src.count("page") != 1 {
			t.Fatalf("STOP = %+v (stopped=%v), pages = %d", stop, stopped, src.count("page"))
		}
	})

	t.Run("stop_file_halts_before_next_local_call", func(t *testing.T) {
		src := &fakeHistory{
			info:  history.ArchiveSource{ID: testSource, History: true, HistoryFill: "local"},
			chats: []history.HistoryChat{{ID: "a", Kind: "dm"}},
			convs: map[string][]history.SourceMessage{"a": historyConv("a", 120, recentStart(120, time.Hour), time.Hour)},
		}
		src.pageCap = 10
		ht := newHistoryTest(t, src)
		ht.cfg.Sources[0].Profile = historyProfileCareful
		src.hook = func(n int, _ history.HistoryQuery) (history.HistoryPage, error, bool) {
			if n == 1 {
				if err := writeStop(ht.e, stopRecord{At: ht.clock.Now(), By: "tool", historyReason: NewReason("stop_file")}); err != nil {
					t.Fatal(err)
				}
			}
			return history.HistoryPage{}, nil, false
		}
		ht.plan(true, nil)
		ht.run()
		if got := src.count("page"); got != 1 {
			t.Fatalf("pages after STOP file = %d, want 1", got)
		}
	})

	t.Run("local_pace_restores_across_restart", func(t *testing.T) {
		src := &fakeHistory{
			info:  history.ArchiveSource{ID: testSource, History: true, HistoryFill: "local"},
			chats: []history.HistoryChat{{ID: "a", Kind: "dm"}},
			convs: map[string][]history.SourceMessage{"a": historyConv("a", 60, recentStart(60, time.Hour), time.Hour)},
		}
		var firstPage time.Time
		src.hook = func(_ int, _ history.HistoryQuery) (history.HistoryPage, error, bool) {
			if firstPage.IsZero() {
				firstPage = src.clock.Now()
			}
			return history.HistoryPage{}, nil, false
		}
		ht := newHistoryTest(t, src)
		ht.cfg.Sources[0].Profile = historyProfileCareful
		ht.plan(true, nil)
		runStart := ht.clock.Now()
		restUntil := runStart.Add(15 * time.Minute)
		changeStatus(ht.data, testSource, func(st *sourceStatus) {
			st.LocalPace = &historyPaceState{
				NotBefore:  restUntil,
				Waiting:    "resting",
				Mult:       4,
				BatchLeft:  250,
				WatchUntil: runStart.Add(time.Hour),
			}
		})
		ht.run()
		if firstPage.Before(restUntil) {
			t.Fatalf("local page ran at %v before restored local rest ended at %v", firstPage, restUntil)
		}
		if st := readStatus(ht.data)[testSource]; st.LocalPace == nil || st.LocalPace.Mult < 4 {
			t.Fatalf("restored local multiplier was lost: %+v", st.LocalPace)
		}
	})

	t.Run("local_slow_rest_does_not_block_remote_anchors", func(t *testing.T) {
		src := &fakeHistory{
			info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
			chats: []history.HistoryChat{{ID: "a", Kind: "dm"}, {ID: "g", Kind: "group"}},
			convs: map[string][]history.SourceMessage{
				// 60 hourly messages ending about 11 h ago, inside the three-day window at any time of day (the cutoff is
				// midnight UTC; recentStart(60, time.Hour) reached 84 h back and lost the oldest in the first half of a UTC day).
				"a": historyConv("a", 60, time.Now().UTC().Add(-70*time.Hour).Truncate(time.Hour), time.Hour),
				"g": historyConv("g", 11, recentStart(11, time.Minute), time.Minute),
			},
		}
		src.convs["g"][5].Mentioned = true
		var anchorTimes []time.Time
		var secondLocalPage time.Time
		src.hook = func(n int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
			if q.Chat == "a" {
				if n == 1 {
					// Simulate one very-slow local page (16 s -> 30 s rest on localPacer).
					src.clock.Advance(16 * time.Second)
				} else if secondLocalPage.IsZero() {
					secondLocalPage = src.clock.Now()
				}
			}
			return history.HistoryPage{}, nil, false
		}
		src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
			anchorTimes = append(anchorTimes, src.clock.Now())
			if q.Cursor == "" {
				hit := history.HistoryAnchor{Chat: "g", Position: "5", Mention: true, At: src.convs["g"][5].At}
				return history.HistoryAnchors{Anchors: []history.HistoryAnchor{hit}, More: true, Next: "last"}, nil, true
			}
			return history.HistoryAnchors{}, nil, true
		}
		src.pageCap = 10
		ht := newHistoryTest(t, src)
		ht.cfg.Sources[0].Profile = historyProfileCareful
		noQuiet := history.KBRange{0, 0}
		ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
		ht.selection(func(s *testSelection) {
			days := 3
			s.History = map[string]testHistorySelection{testSource: {BackDays: &days}}
		})
		ht.plan(true, nil)
		cut, end := ht.e.CutoffFor(3), ht.clock.Now()
		writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
			Source: testSource, Since: cut,
			Years: []historyAnchorYear{{Year: end.Year(), Since: cut, Until: end,
				Periods: []historyAnchorPeriod{{Since: cut, Until: end}}}},
		})
		runStart := ht.clock.Now()
		ht.run()

		if len(anchorTimes) != 2 {
			t.Fatalf("expected 2 anchor calls, got %d", len(anchorTimes))
		}
		if src.most.Load() != 1 {
			t.Fatalf("max in-flight calls = %d, want 1", src.most.Load())
		}
		// Remote anchors must proceed during localPacer's 30 s rest without blocking.
		if !anchorTimes[0].Before(secondLocalPage) {
			t.Fatalf("first remote anchor %v did not run while local rested until %v", anchorTimes[0], secondLocalPage)
		}
		// Meanwhile the second local page waited out its 30 s rest (and nowhere near 30 m).
		if wait := secondLocalPage.Sub(runStart); wait < 30*time.Second || wait >= 5*time.Minute {
			t.Fatalf("second local page ran after %v, want within [30s, 5m)", wait)
		}
		if !slices.Equal(ht.kept("g"), []int{5}) || len(ht.kept("a")) != 60 {
			t.Fatalf("incomplete archive after isolated slow rest: a=%d g=%v", len(ht.kept("a")), ht.kept("g"))
		}
	})

	t.Run("kb_history_resume_slow_safe_on_both_tracks", func(t *testing.T) {
		src := &fakeHistory{
			info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
			chats: []history.HistoryChat{{ID: "a", Kind: "dm"}, {ID: "g", Kind: "group"}},
			convs: map[string][]history.SourceMessage{
				"a": historyConv("a", 45, recentStart(45, time.Hour), time.Hour),
				"g": historyConv("g", 11, recentStart(11, time.Minute), time.Minute),
			},
		}
		src.convs["g"][5].Mentioned = true
		var localTimes []time.Time
		var anchorTimes []time.Time
		src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
			if q.Chat == "a" {
				localTimes = append(localTimes, src.clock.Now())
			}
			return history.HistoryPage{}, nil, false
		}
		src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
			anchorTimes = append(anchorTimes, src.clock.Now())
			if q.Cursor == "" {
				hit := history.HistoryAnchor{Chat: "g", Position: "5", Mention: true, At: src.convs["g"][5].At}
				return history.HistoryAnchors{Anchors: []history.HistoryAnchor{hit}, More: true, Next: "p2"}, nil, true
			}
			return history.HistoryAnchors{}, nil, true
		}
		src.pageCap = 10
		ht := newHistoryTest(t, src)
		ht.cfg.Sources[0].Profile = historyProfileCareful
		noQuiet := history.KBRange{0, 0}
		ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
		ht.selection(func(s *testSelection) {
			days := 3
			s.History = map[string]testHistorySelection{testSource: {BackDays: &days}}
		})
		ht.plan(false, nil)
		cut, end := ht.e.CutoffFor(3), ht.clock.Now()
		writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
			Source: testSource, Since: cut,
			Years: []historyAnchorYear{{Year: end.Year(), Since: cut, Until: end,
				Periods: []historyAnchorPeriod{{Since: cut, Until: end}}}},
		})
		if _, err := ht.driver.Call(context.Background(), "kb_history_resume",
			[]byte(`{"source":"chat","slow":true}`)); err != nil {
			t.Fatalf("kb_history_resume(slow=true): %v", err)
		}
		ht.run()

		if len(localTimes) < 3 || len(anchorTimes) != 2 {
			t.Fatalf("calls local=%d anchors=%d", len(localTimes), len(anchorTimes))
		}
		if src.most.Load() != 1 {
			t.Fatalf("max in-flight calls = %d, want 1", src.most.Load())
		}
		// Local slow-start intervals stay bounded by IntervalCap (2 s) and elevated above normal 0.22 s.
		for i := 1; i < len(localTimes); i++ {
			if gap := localTimes[i].Sub(localTimes[i-1]); gap < 720*time.Millisecond || gap > 2*time.Second+10*time.Millisecond {
				t.Fatalf("local slow-start gap %d = %v, want within [720ms, 2s]", i, gap)
			}
		}
		// Remote slow-start intervals honor careful's slowest pace (20-60 s).
		if gap := anchorTimes[1].Sub(anchorTimes[0]); gap < 20*time.Second || gap > time.Minute+10*time.Millisecond {
			t.Fatalf("remote slow-start anchor gap = %v, want within [20s, 60s]", gap)
		}
		if st := readStatus(ht.data)[testSource]; st.State != "done" || st.SlowPending || st.SlowUntil.IsZero() {
			t.Fatalf("status after slow resume: %+v", st)
		}
	})
}

// Unit tests verifying profile-driven slow backoff fields on historyPace: local thresholds/caps/rests are decoupled
// from remote profiles, careful/standard keep 100% existing 5s/30m/very_slow_twice behavior, and zero-value literals
// fall back cleanly to legacy defaults.
func TestHistoryLocalSlowBackoffDecoupledFromRemote(t *testing.T) {
	zone := time.UTC
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, zone)

	t.Run("local_slow_rest_cap_and_recovery", func(t *testing.T) {
		pc := newHistoryPacer(historyProfile(historyProfileLocal), mrand.New(mrand.NewPCG(11, 12)), zone, now, time.Time{})
		for i := 0; i < 20; i++ {
			if v := pc.observe("history", "ok", 150*time.Millisecond, now); v.slow || v.verySlow || v.rest > 0 {
				t.Fatalf("normal local call %d: %+v", i, v)
			}
		}
		if p := pc.pace; p.SlowFloor != 5*time.Second || p.IntervalCap != 2*time.Second || p.NormalRun != 10 || p.RecoverFactor != 0.5 {
			t.Fatalf("local pace = %+v", p)
		}
		for _, d := range []time.Duration{3 * time.Second, 4 * time.Second, 4900 * time.Millisecond, 5 * time.Second} {
			if v := pc.observe("history", "ok", d, now); v.slow || v.verySlow || v.rest != 0 || pc.mult != 1 {
				t.Fatalf("local call at %v: %+v mult=%v", d, v, pc.mult)
			}
		}
		v1 := pc.observe("history", "ok", 6*time.Second, now)
		if !v1.slow || v1.verySlow || v1.rest != 0 || v1.stop.Code != "" || pc.mult != 2 {
			t.Fatalf("first 6s local call: %+v mult=%v", v1, pc.mult)
		}
		v2 := pc.observe("history", "ok", 6*time.Second, now)
		if !v2.slow || v2.verySlow || v2.rest != 0 || v2.stop.Code != "" {
			t.Fatalf("second >5s local call: %+v", v2)
		}
		// Third >5 s slow call among the last 20 triggers a 10-30 s rest and caps intervals at 2 s.
		v3 := pc.observe("history", "ok", 6*time.Second, now)
		if !v3.slow || v3.verySlow || v3.stop.Code != "" {
			t.Fatalf("third >5s local call: %+v", v3)
		}
		if v3.rest < 10*time.Second || v3.rest > 30*time.Second {
			t.Fatalf("local repeated slow rest = %v, want within [10s, 30s]", v3.rest)
		}
		if v3.note.Code != "slow_repeated" || v3.note.Args["seconds"] == "" || v3.note.Args["minutes"] != "" {
			t.Fatalf("local repeated slow note = %+v, want seconds arg and no minutes", v3.note)
		}
		if txt := historyReasonText(testLanguage{}, v3.note); strings.Contains(txt, "{") || strings.Contains(txt, "0 minutes") {
			t.Fatalf("bad local repeated slow reason text: %q", txt)
		}
		if pc.mult != pc.maxMult() {
			t.Fatalf("mult = %v, want maxMult %v", pc.mult, pc.maxMult())
		}
		for i := 0; i < 100; i++ {
			if d := pc.interval(false, now); d > 2*time.Second || d < 720*time.Millisecond {
				t.Fatalf("local slowest interval = %v, want within [720ms, 2s]", d)
			}
		}
		want := pc.maxMult()
		for i := 1; i <= 40; i++ {
			pc.observe("history", "ok", 150*time.Millisecond, now)
			if i%10 == 0 {
				want = max(1, want*0.5)
			}
			if pc.mult != want {
				t.Fatalf("after %d normal calls mult = %v, want %v", i, pc.mult, want)
			}
		}
		if pc.mult != 1 {
			t.Fatalf("local recovery incomplete: mult = %v", pc.mult)
		}
	})

	t.Run("local_two_16s_calls_rest_30s_and_never_stop", func(t *testing.T) {
		pc := newHistoryPacer(historyProfile(historyProfileLocal), mrand.New(mrand.NewPCG(13, 14)), zone, now, time.Time{})
		v1 := pc.observe("history", "ok", 16*time.Second, now)
		if !v1.verySlow || v1.rest != 30*time.Second || v1.stop.Code != "" {
			t.Fatalf("first 16s local call: %+v", v1)
		}
		if v1.note.Code != "very_slow" || v1.note.Args["seconds"] != "30" || v1.note.Args["minutes"] != "" {
			t.Fatalf("first 16s local note = %+v", v1.note)
		}
		if !pc.watchUntil.IsZero() {
			t.Fatalf("local watchUntil = %v, want zero", pc.watchUntil)
		}
		// Second consecutive >15 s call 35 s later must again rest 30 s and NEVER stop with very_slow_twice.
		v2 := pc.observe("history", "ok", 18*time.Second, now.Add(35*time.Second))
		if !v2.verySlow || v2.rest != 30*time.Second || v2.stop.Code != "" {
			t.Fatalf("second 18s local call: %+v", v2)
		}
		if !pc.watchUntil.IsZero() {
			t.Fatalf("local watchUntil after second call = %v, want zero", pc.watchUntil)
		}
	})

	t.Run("remote_careful_and_standard_preserve_5s_30m_and_very_slow_twice", func(t *testing.T) {
		for _, prof := range []string{historyProfileCareful, historyProfileStandard} {
			t.Run(prof, func(t *testing.T) {
				pc := newHistoryPacer(historyProfile(prof), mrand.New(mrand.NewPCG(15, 16)), zone, now, time.Time{})
				if p := pc.pace; p.SlowFloor != 2*time.Second || p.VerySlow != 5*time.Second || p.IntervalCap != time.Minute ||
					p.NormalRun != 25 || p.RecoverFactor != 0.8 {
					t.Fatalf("remote pace = %+v", p)
				}
				v1 := pc.observe("history", "ok", 6*time.Second, now)
				if !v1.verySlow || v1.rest != 30*time.Minute || v1.stop.Code != "" {
					t.Fatalf("%s first 6s call: %+v", prof, v1)
				}
				if v1.note.Code != "very_slow" || v1.note.Args["minutes"] != "30" {
					t.Fatalf("%s very_slow note = %+v, want minutes=30", prof, v1.note)
				}
				v2 := pc.observe("history", "ok", 6*time.Second, now.Add(40*time.Minute))
				if v2.stop.Code != "very_slow_twice" || v2.stop.Args["minutes"] != "30" {
					t.Fatalf("%s second 6s call = %+v, want very_slow_twice minutes=30", prof, v2)
				}
			})
		}
	})

	t.Run("recovery_defaults_preserve_disabled_watch", func(t *testing.T) {
		for _, factor := range []float64{0, -1, 1, 2} {
			p := normalizeHistoryPace(historyPace{SlowFloor: time.Second, RecoverFactor: factor})
			if p.NormalRun != 25 || p.RecoverFactor != 0.8 || p.VerySlowWatch != 0 {
				t.Fatalf("normalized pace = %+v", p)
			}
		}
	})

	t.Run("zero_value_history_pace_falls_back_to_legacy_remote_defaults", func(t *testing.T) {
		pc := newHistoryPacer(historyPace{Interval: historyRange(3, 8), Batch: historyRange(50, 150)},
			mrand.New(mrand.NewPCG(17, 18)), zone, now, time.Time{})
		if pc.pace.IntervalCap != time.Minute || pc.pace.SlowFloor != 2*time.Second || pc.pace.VerySlow != 5*time.Second ||
			pc.pace.SlowRest != (history.KBRange{600, 1200}) || pc.pace.VerySlowRest != 30*time.Minute ||
			pc.pace.VerySlowWatch != 30*time.Minute {
			t.Fatalf("normalized zero-value pace = %+v", pc.pace)
		}
		v1 := pc.observe("history", "ok", 6*time.Second, now)
		if !v1.verySlow || v1.rest != 30*time.Minute {
			t.Fatalf("zero-value pace first 6s call = %+v", v1)
		}
		if v2 := pc.observe("history", "ok", 6*time.Second, now.Add(40*time.Minute)); v2.stop.Code != "very_slow_twice" {
			t.Fatalf("zero-value pace second 6s call = %+v, want very_slow_twice", v2)
		}
	})

	t.Run("local_slow_factor_and_resume_slow_stay_bounded", func(t *testing.T) {
		lp := localPaceFor(history.KBHistorySource{Profile: historyProfileCareful, SlowFactor: 50})
		pc := newHistoryPacer(lp, mrand.New(mrand.NewPCG(19, 20)), zone, now, now.Add(historySlowStart))
		if pc.maxMult() != 1 {
			t.Fatalf("large slow_factor maxMult = %v, want 1", pc.maxMult())
		}
		// Base interval is [4, 11] s (> 2 s cap), so explicit SlowFactor must not be shrunk below its base range.
		for i := 0; i < 50; i++ {
			if d := pc.interval(false, now); d < 4*time.Second || d > 11*time.Second+time.Millisecond {
				t.Fatalf("large slow_factor interval = %v, want within [4s, 11s]", d)
			}
		}
	})

	t.Run("local_restore_drops_stale_watch_until", func(t *testing.T) {
		pc := newHistoryPacer(historyProfile(historyProfileLocal), mrand.New(mrand.NewPCG(21, 22)), zone, now, time.Time{})
		pc.restore(historyPaceState{Mult: 4, BatchLeft: 100, WatchUntil: now.Add(time.Hour)}, now)
		if !pc.watchUntil.IsZero() {
			t.Fatalf("local restore kept stale watchUntil = %v", pc.watchUntil)
		}
		if v := pc.observe("history", "ok", 16*time.Second, now.Add(time.Minute)); v.stop.Code != "" || v.rest != 30*time.Second {
			t.Fatalf("local call after restoring stale watchUntil = %+v", v)
		}
	})
}

// Switching from local to ephemeral mid-run while remotePacer has an active carried-over quiet period immediately
// honors remotePacer's quiet period on the very next archive.history call.
func TestHistoryFillSwitchHonorsRemoteQuietImmediately(t *testing.T) {
	msgs := historyConv("a", 60, recentStart(60, time.Hour), time.Hour)
	var pageTimes []time.Time
	src := &fakeHistory{
		info:  history.ArchiveSource{ID: testSource, History: true, HistoryFill: "local"},
		chats: []history.HistoryChat{{ID: "a", Kind: "dm"}},
		convs: map[string][]history.SourceMessage{"a": msgs},
	}
	src.hook = func(n int, _ history.HistoryQuery) (history.HistoryPage, error, bool) {
		pageTimes = append(pageTimes, src.clock.Now())
		if n == 1 {
			return history.HistoryPage{Messages: []history.SourceMessage{msgs[59]}, More: true, Older: "45", Fill: "ephemeral"}, nil, true
		}
		return history.HistoryPage{}, nil, false
	}
	ht := newHistoryTest(t, src)
	ht.cfg.Sources[0].Profile = historyProfileCareful
	noQuiet := history.KBRange{0, 0}
	ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
	ht.plan(true, nil)

	runStart := ht.clock.Now()
	remoteUntil := runStart.Add(90 * time.Minute)
	changeStatus(ht.data, testSource, func(st *sourceStatus) {
		st.Pace = &historyPaceState{NotBefore: remoteUntil, Waiting: "quiet", Mult: 1, BatchLeft: 50}
	})
	ht.run()

	if len(pageTimes) < 2 {
		t.Fatalf("expected >= 2 pages, got %d", len(pageTimes))
	}
	if pageTimes[0].Sub(runStart) > time.Second {
		t.Fatalf("initial local page was blocked by remote quiet: %v", pageTimes[0].Sub(runStart))
	}
	if pageTimes[1].Before(remoteUntil) {
		t.Fatalf("page 2 after switch to ephemeral ran at %v before remote quiet ended at %v", pageTimes[1], remoteUntil)
	}
}

// Regression test for dual-track retry_wait when all chats are in retry backoff (delay > 0), localHold is empty,
// and the remaining retry window is shorter than localPacer's next interval (e.g. 50 ms < 100-300 ms). The loop
// must enter retry_wait rather than falling through to work[i] (where i may equal len(work)) or reading before retryAt.
func TestHistoryDualTrackShortRetryWaitDoesNotPanicOrReadEarly(t *testing.T) {
	for _, remoteState := range []string{"careful", "quiet"} {
		t.Run(remoteState, func(t *testing.T) {
			src := &fakeHistory{
				info:  history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
				chats: []history.HistoryChat{{ID: "a", Kind: "dm"}, {ID: "g", Kind: "group"}},
				convs: map[string][]history.SourceMessage{
					"a": historyConv("a", 30, recentStart(30, time.Hour), time.Hour),
					"g": historyConv("g", 11, recentStart(11, time.Minute), time.Minute),
				},
			}
			src.convs["g"][5].Mentioned = true

			ht := newHistoryTest(t, src)
			ht.cfg.Sources[0].Profile = historyProfileCareful
			noQuiet := history.KBRange{0, 0}
			ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
			ht.selection(func(s *testSelection) {
				days := 3
				s.History = map[string]testHistorySelection{testSource: {BackDays: &days}}
			})
			ht.plan(true, nil)
			cut, end := ht.e.CutoffFor(3), ht.clock.Now()
			writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
				Source: testSource, Since: cut,
				Years: []historyAnchorYear{{Year: end.Year(), Since: cut, Until: end,
					Periods: []historyAnchorPeriod{{Since: cut, Until: end}}}},
			})

			var retryAt time.Time
			var secondLocalAt time.Time
			src.hook = func(n int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
				if q.Chat == "a" {
					if n == 1 {
						return history.HistoryPage{Deferred: true, Retry: true, DeferredReason: "local_gap"}, nil, true
					}
					if secondLocalAt.IsZero() {
						secondLocalAt = src.clock.Now()
					}
				}
				return history.HistoryPage{}, nil, false
			}
			src.anchorHook = func(q history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
				if q.Cursor == "" {
					retryAt = ht.state("a").RetryAt
					if retryAt.IsZero() {
						t.Fatal("expected chat a to have a retry deadline before anchor search")
					}
					// Advance to 50 ms before retryAt so delay (50 ms) < localPacer interval (100-300 ms) while
					// workLoop's index i == len(work) == 1.
					if gap := retryAt.Add(-50 * time.Millisecond).Sub(ht.clock.Now()); gap > 0 {
						ht.clock.Advance(gap)
					}
					if remoteState == "quiet" {
						ht.d.remotePacer.notBefore = retryAt.Add(time.Hour)
						ht.d.remotePacer.waiting = "quiet"
						ht.d.remotePacer.notBeforeLogged = true
					}
					// Keep chat g anchorless on page 1 so chat a stays the sole active work item in retry backoff
					// when the dual-track loop evaluates the 50 ms retry_wait boundary.
					return history.HistoryAnchors{More: true, Next: "p2"}, nil, true
				}
				hit := history.HistoryAnchor{Chat: "g", Position: "5", Mention: true, At: src.convs["g"][5].At}
				return history.HistoryAnchors{Anchors: []history.HistoryAnchor{hit}}, nil, true
			}

			ht.run()

			if secondLocalAt.IsZero() {
				t.Fatal("chat a was never retried")
			}
			if secondLocalAt.Before(retryAt) {
				t.Fatalf("chat a retried early at %v before retryAt %v", secondLocalAt, retryAt)
			}
			if st := ht.state("a"); st.State != history.HistoryDone {
				t.Fatalf("chat a state %+v, want done", st)
			}
			if st := ht.state("g"); st.State != history.HistoryDone {
				t.Fatalf("chat g state %+v, want done", st)
			}
		})
	}
}

func TestHistoryLocalOnlyFastTrack(t *testing.T) {
	ht, w, _ := proofFixture(t)
	d := ht.d
	d.info.HistoryFill = "ephemeral"
	ht.cfg.Sources[0].PageLimit = 0
	p := historyProfile("careful")
	p.Interval, p.LongChance, p.QuietPerDay = historyRange(3, 3), 0, historyRange(0, 0)
	r := newHistoryPacer(p, d.rng, time.UTC, d.now(), time.Time{})
	l := newHistoryPacer(historyProfile("local"), d.rng, time.UTC, d.now(), time.Time{})
	d.remotePacer, d.localPacer = r, l
	r.nextLongRest = d.now()
	rb, lb := r.batchLeft, l.batchLeft
	var local bool
	ht.src.hook = func(int, history.HistoryQuery) (history.HistoryPage, error, bool) {
		return history.HistoryPage{LocalOnly: local}, nil, true
	}
	ht.src.took = 0
	for i, hit := range []bool{true, true, false, true, false, true, true} {
		local = hit
		before := d.now()
		_, c, err := d.page(context.Background(), w, history.HistoryQuery{})
		if err != nil || c.err != nil {
			t.Fatalf("page %d: %v %v", i, err, c.err)
		}
		gap := d.now().Sub(before)
		switch i {
		case 0, 3, 5:
			if gap != 3*time.Second {
				t.Fatalf("page %d: cooldown %s", i, gap)
			}
		default:
			if gap < 80*time.Millisecond || gap > 220*time.Millisecond {
				t.Fatalf("page %d: local wait %s", i, gap)
			}
		}
		if hit {
			lb--
			if c.pacer != l || !r.nextCall.IsZero() || d.status(testSource).LastCall.Track != "local" {
				t.Fatal("local hit consumed remote cooldown or logged on wrong track")
			}
		} else {
			rb--
			if c.pacer != r || !r.nextCall.Equal(d.now().Add(3*time.Second)) {
				t.Fatal("missing post-remote cooldown")
			}
		}
		if i == 1 {
			if r.callsSinceLongRest != 0 || !r.lastCall.IsZero() || len(r.recent) != 0 {
				t.Fatal("local cold start changed remote state")
			}
			r.nextLongRest = time.Time{}
		}
		if rb != r.batchLeft || lb != l.batchLeft {
			t.Fatalf("page %d: batches %d/%d", i, r.batchLeft, l.batchLeft)
		}
	}
	if len(r.samples["history"]) != 2 || len(r.recent) != 2 || r.callsSinceLongRest != 2 || len(l.samples["history"]) != 5 {
		t.Fatalf("observations remote=%+v local=%+v", r.snapshot(), l.snapshot())
	}
	for _, hold := range []string{"resting", "paused", "quiet"} {
		end := d.now().Add(time.Minute)
		if hold == "quiet" {
			r.quietDay = d.now().UTC().Format("2006-01-02")
			r.quiet = [][2]time.Time{{d.now().Add(time.Millisecond), end}}
		} else {
			r.waiting, r.notBefore = hold, end
		}
		if _, _, err := d.page(context.Background(), w, history.HistoryQuery{}); err != nil || d.now().Before(end) {
			t.Fatalf("%s bypass: %v", hold, err)
		}
	}
}

func TestHistoryPageLimitNegotiation(t *testing.T) {
	ht, w, _ := proofFixture(t)
	d := ht.d
	src := &ht.cfg.Sources[0]
	src.Profile = "careful"
	d.remotePacer = newHistoryPacer(PaceFor(*src), d.rng, time.UTC, d.now(), time.Time{})
	d.localPacer = newHistoryPacer(localPaceFor(*src), d.rng, time.UTC, d.now(), time.Time{})
	for _, tc := range []struct {
		hint, override, explicit int
		fill, around             string
		want                     int
	}{
		{-1, 0, 0, "", "", 50}, {90, 0, 0, "", "", 90}, {999, 0, 0, "", "", 200},
		{90, 100, 0, "", "", 90}, {90, 20, 0, "", "", 20}, {90, 0, 0, "", "7", 50},
		{90, 0, 1, "", "7", 1}, {90, 0, 999, "", "", 90}, {0, 50, 0, "local", "", 200},
		{90, 50, 0, "local", "", 90}, {90, 0, 0, "local", "7", 90},
	} {
		d.info.HistoryFill, d.info.HistoryPageLimit, src.PageLimit = tc.fill, tc.hint, tc.override
		_, _, err := d.page(context.Background(), w, history.HistoryQuery{Around: tc.around, Limit: tc.explicit})
		if err != nil || ht.src.queries[len(ht.src.queries)-1].Limit != tc.want {
			t.Fatalf("%+v: queries=%+v err=%v", tc, ht.src.queries, err)
		}
	}
}
