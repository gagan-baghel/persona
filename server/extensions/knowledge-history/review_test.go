package kbhistory

import (
	"context"
	"errors"
	mrand "math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

// Regressions: positions read outside every window are not counted as covered, so a window an anchor found later
// widens over them reads them again, and nothing within 50 of an anchor goes missing.
func TestHistoryPositionalWindowWidensOverDroppedReads(t *testing.T) {
	const n = 1000
	msgs := historyConv("g", n, recentStart(n, 10*time.Minute), 10*time.Minute, 850, 990)
	src := positionalSource("g", msgs, 850, 990)
	src.convs["g"][895].Mine = true // the search missed it; found when the lower window is read
	ht := newHistoryTest(t, src)
	ht.plan(true, nil)
	ht.run()
	if got := ht.kept("g"); !slices.Equal(got, span(800, n-1)) {
		t.Fatalf("kept %v", got)
	}
	if st := ht.state("g"); st.State != history.HistoryDone {
		t.Fatalf("state %+v", st)
	}
}

// An uncovered year before the conversation began is not streamed through: one page around position 0 says when it
// began, and the years before that are dropped, so the calls stay close to the windows' own.
func TestHistoryFallbackSkipsYearsBeforeTheChat(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	const n = 1150
	start := now.Add(-8 * 24 * time.Hour)
	msgs := historyConv("g", n, start, 10*time.Minute, 300, 900)
	src := positionalSource("g", msgs, 300, 900)
	ht := newHistoryTest(t, src)
	ht.clock.t = now
	ht.plan(true, nil)
	ht.run()
	if got := ht.kept("g"); !slices.Equal(got, append(span(250, 350), span(850, 950)...)) {
		t.Fatalf("kept %v", got)
	}
	probes := 0
	for _, q := range src.queries {
		if q.Around == "0" {
			probes++
		}
	}
	if probes != 1 || src.count("page") > 20 {
		t.Fatalf("%d pages (%d probes) for two windows: %+v", src.count("page"), probes, src.queries)
	}
	st := ht.state("g")
	if st.State != history.HistoryDone || !st.Positions.Start.Equal(start) || len(st.Positions.Fallback) != 0 {
		t.Fatalf("state %+v %+v", st, st.Positions)
	}
}

// A pause the source asked for outlives the process: a restart in the middle of it waits out what is left before
// the next call, at the pace it had.
func TestHistoryPauseSurvivesARestart(t *testing.T) {
	src := &fakeHistory{chats: []history.HistoryChat{{ID: "a", Kind: "dm"}}, convs: map[string][]history.SourceMessage{"a": historyConv("a", 60, recentStart(60, time.Hour), time.Hour)}}
	var pacedAt, nextAt time.Time
	src.hook = func(k int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
		switch k {
		case 2:
			pacedAt = src.clock.Now()
			return history.HistoryPage{Pace: &history.Pace{RetryAfterMS: 3600_000}}, nil, true
		case 3:
			nextAt = src.clock.Now()
		}
		return history.HistoryPage{}, nil, false
	}
	ht := newHistoryTest(t, src)
	ht.plan(true, nil)
	ctx, cancel := context.WithCancel(context.Background())
	ht.d.sleep = func(ctx context.Context, d time.Duration) error {
		if !pacedAt.IsZero() && ht.clock.Now().Sub(pacedAt) > time.Minute {
			cancel() // the process goes a minute into the pause
		}
		return ht.clock.Sleep(ctx, d)
	}
	if err := ht.d.runOnce(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("first run: %v", err)
	}
	if src.count("page") != 2 {
		t.Fatalf("%d pages", src.count("page"))
	}
	// A new process.
	ht.d.sleep, ht.d.instance = ht.clock.Sleep, "test-2"
	ht.run()
	if nextAt.Sub(pacedAt) < time.Hour {
		t.Fatalf("read again %v after a retry_after of an hour", nextAt.Sub(pacedAt))
	}
	if got := ht.kept("a"); len(got) != 60 {
		t.Fatalf("kept %d", len(got))
	}
}

// What the pacer watches for carries over a restart: a very slow call after it, within the watch of the one before,
// still stops; the multiplier stays.
func TestHistoryPacerStateCarriesOver(t *testing.T) {
	zone := time.UTC
	now := time.Date(2026, 11, 8, 10, 0, 0, 0, zone)
	pc := newHistoryPacer(historyProfile("standard"), mrand.New(mrand.NewPCG(3, 4)), zone, now, time.Time{})
	if v := pc.observe("history", "ok", 6*time.Second, now); !v.verySlow || v.rest == 0 {
		t.Fatalf("very slow: %+v", v)
	}
	pc.quietUntil(now)
	saved := pc.snapshot()
	pc2 := newHistoryPacer(historyProfile("standard"), mrand.New(mrand.NewPCG(5, 6)), zone, now, time.Time{})
	pc2.restore(saved, now.Add(time.Minute))
	if pc2.mult != pc.mult || pc2.batchLeft != pc.batchLeft || !slices.Equal(pc2.quiet, pc.quiet) {
		t.Fatalf("restored %+v from %+v", pc2, pc)
	}
	if v := pc2.observe("history", "ok", 6*time.Second, now.Add(40*time.Minute)); v.stop.Code != "very_slow_twice" {
		t.Fatalf("the watch was lost: %+v", v)
	}
}

// Very slow is 5 s for pages whatever their baseline (so it trips before a source's own 8 s timeouts), and only
// images get a threshold from their baseline.
func TestHistoryVerySlowIsAbsoluteForPages(t *testing.T) {
	now := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	pc := newHistoryPacer(historyProfile("standard"), mrand.New(mrand.NewPCG(3, 4)), time.UTC, now, time.Time{})
	for i := 0; i < historyBaselineCalls; i++ {
		pc.observe("history", "ok", 2*time.Second, now)
		pc.observe(historyImageMethod, "ok", 2*time.Second, now)
	}
	if v := pc.observe("history", "ok", 5500*time.Millisecond, now); !v.verySlow {
		t.Fatalf("a 5.5 s page with a 2 s baseline: %+v", v)
	}
	if v := pc.observe(historyImageMethod, "ok", 5500*time.Millisecond, now); v.verySlow {
		t.Fatalf("a 5.5 s image with a 2 s baseline: %+v", v)
	}
}

// A slow start's two hours count from the first call, however long after the resume it comes.
func TestHistorySlowStartFromTheFirstCall(t *testing.T) {
	src := &fakeHistory{chats: []history.HistoryChat{{ID: "a", Kind: "dm"}}, convs: map[string][]history.SourceMessage{"a": historyConv("a", 30, recentStart(30, time.Hour), time.Hour)}}
	ht := newHistoryTest(t, src)
	ht.plan(true, nil)
	changeStatus(ht.data, testSource, func(st *sourceStatus) { st.SlowPending = true })
	ht.clock.Advance(3 * time.Hour) // a quiet period, a rest, another process: the import starts later
	first := ht.clock.Now()
	ht.run()
	st := ht.d.status(testSource)
	if st.SlowPending || st.SlowUntil.Before(first.Add(historySlowStart)) {
		t.Fatalf("status %+v (first call after %v)", st, first)
	}
}

// Not ready right after a call of ours went through stops (the call may have caused it); at the start of a run it
// pauses.
func TestHistoryNotReadyAfterACallStops(t *testing.T) {
	notReady := &testWireError{Code: "NOT_READY"}
	src := &fakeHistory{chats: []history.HistoryChat{{ID: "a", Kind: "dm"}}, convs: map[string][]history.SourceMessage{"a": historyConv("a", 60, recentStart(60, time.Hour), time.Hour)}}
	src.hook = func(k int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
		if k == 1 || k == 3 {
			return history.HistoryPage{}, notReady, true
		}
		return history.HistoryPage{}, nil, false
	}
	ht := newHistoryTest(t, src)
	ht.plan(true, nil)
	ht.run()
	stop, stopped := readStop(ht.e)
	if !stopped || stop.Code != "not_ready_after_call" || src.count("page") != 3 {
		t.Fatalf("STOP %+v %v after %d pages", stop, stopped, src.count("page"))
	}
	if st := ht.d.status(testSource); st.LastPause == nil || st.LastPause.Args["code"] != "not_ready" {
		t.Fatalf("the first not ready did not pause: %+v", st)
	}
}

// An image download a stop cuts short leaves its page unwritten and the cursor where it was: after the resume the
// page is read again and every image saved (the one saved before is not asked for again), with no placeholder left.
func TestHistoryImageCutShortIsNotLost(t *testing.T) {
	msgs := historyConv("a", 30, recentStart(30, time.Hour), time.Hour)
	msgs[25].Type, msgs[25].Media = "IMAGE", []string{"img-25"}
	msgs[27].Type, msgs[27].Media = "IMAGE", []string{"img-27"}
	var mu sync.Mutex
	asked := map[string]int{}
	src := &fakeHistory{info: history.ArchiveSource{ID: testSource, History: true, Media: true},
		chats: []history.HistoryChat{{ID: "a", Kind: "dm"}}, convs: map[string][]history.SourceMessage{"a": msgs},
		media: func(ref string) (history.Media, error) {
			mu.Lock()
			defer mu.Unlock()
			asked[ref]++
			if ref == "img-27" && asked[ref] == 1 {
				return history.Media{}, &testWireError{Code: "MAIN_QUEUE_TIMEOUT"}
			}
			return history.Media{Mime: "image/png", Data: []byte("png")}, nil
		}}
	ht := newHistoryTest(t, src)
	ht.e.AttachmentDaysBySource = map[string]int{testSource: 3650}
	ht.d.notify = func(context.Context, string, historyReason) {}
	ht.plan(true, nil)
	ht.run()
	if stop, stopped := readStop(ht.e); !stopped || stop.Code != "call_timeout" {
		t.Fatalf("STOP %+v", stop)
	}
	if got := ht.kept("a"); len(got) != 0 {
		t.Fatalf("the cut page was written: %v", got)
	}
	if st := ht.state("a"); st.Cursor != "" || st.Read != 0 {
		t.Fatalf("moved past the cut page: %+v", st)
	}
	if err := ht.e.RemoveStop(); err != nil {
		t.Fatal(err)
	}
	ht.run()
	if got := ht.kept("a"); !slices.Equal(got, span(0, 29)) {
		t.Fatalf("kept %v", got)
	}
	text := ht.text("a")
	if strings.Count(text, "[image](fetched:") != 2 || strings.Count(text, "[image]") != 2 {
		t.Fatalf("archived:\n%s", text)
	}
	if asked["img-25"] != 1 || asked["img-27"] != 2 {
		t.Fatalf("asked %v", asked)
	}
}

// A transient error on an image pauses and asks for the same image again.
func TestHistoryImageTransientRetries(t *testing.T) {
	msgs := historyConv("a", 10, recentStart(10, time.Hour), time.Hour)
	msgs[5].Type, msgs[5].Media = "IMAGE", []string{"img-5"}
	n := 0
	src := &fakeHistory{info: history.ArchiveSource{ID: testSource, History: true, Media: true},
		chats: []history.HistoryChat{{ID: "a", Kind: "dm"}}, convs: map[string][]history.SourceMessage{"a": msgs},
		media: func(ref string) (history.Media, error) {
			if n++; n == 1 {
				return history.Media{}, &testWireError{Code: "busy"}
			}
			return history.Media{Mime: "image/png", Data: []byte("png")}, nil
		}}
	ht := newHistoryTest(t, src)
	ht.e.AttachmentDaysBySource = map[string]int{testSource: 3650}
	ht.plan(true, nil)
	ht.run()
	if n != 2 || !strings.Contains(ht.text("a"), "[image](fetched:") {
		t.Fatalf("%d media calls:\n%s", n, ht.text("a"))
	}
}
