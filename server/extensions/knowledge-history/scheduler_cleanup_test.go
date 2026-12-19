package kbhistory

import (
	"context"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

func wholeStepFixture(t *testing.T, messages, estimate int) (*historyTest, historyWork) {
	t.Helper()
	src := &fakeHistory{
		chats: []history.HistoryChat{{ID: "a", Kind: "group", Estimate: estimate}},
		convs: map[string][]history.SourceMessage{"a": historyConv("a", messages, recentStart(messages, time.Hour), time.Hour)},
	}
	ht := newHistoryTest(t, src)
	plan := ht.plan(true, map[string]string{"a": "full"})
	chat := chatOf(plan, "a")
	if chat == nil {
		t.Fatal("plan has no chat a")
	}
	w := historyWork{chat: *chat, id: archiveID(testSource, "a"), need: Need(ht.e.Selection(), testSource, *chat)}
	ht.d.source, ht.d.info, ht.d.zone = testSource, src.info, time.UTC
	ht.d.remotePacer = newHistoryPacer(PaceFor(ht.cfg.Sources[0]), ht.d.rng, time.UTC, ht.clock.Now(), time.Time{})
	ht.d.yields = map[string]float64{w.id: 10}
	return ht, w
}

// A pace pause, a source stop and a call stop are not pages: saving their paused checkpoint must not record a zero
// yield and pull the chat down the ranking. A deferred answer is an empty answer and does record zero, as does a
// committed page with the messages it returned.
func TestHistoryYieldOnlyForPagesAndDeferredAnswers(t *testing.T) {
	for _, tc := range []struct {
		name     string
		page     history.HistoryPage
		err      error
		lastOK   bool
		deferred bool
	}{
		{name: "pace pause", page: history.HistoryPage{Pace: &history.Pace{RetryAfterMS: 1000}}},
		{name: "source stop", page: history.HistoryPage{Pace: &history.Pace{Stop: true, Reason: "unit"}}},
		{name: "call stop after success", err: &testWireError{Code: "NOT_READY"}, lastOK: true},
		{name: "deferred answer", page: retryPage(5), deferred: true},
		{name: "committed page"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ht, w := wholeStepFixture(t, 30, 500)
			ht.d.lastOK = tc.lastOK
			if tc.page.Pace != nil || tc.page.Deferred || tc.err != nil {
				ht.src.hook = func(int, history.HistoryQuery) (history.HistoryPage, error, bool) {
					return tc.page, tc.err, true
				}
			}
			_, err := ht.d.step(context.Background(), &w, nil)
			switch tc.name {
			case "source stop", "call stop after success":
				var h *Halt
				if !errors.As(err, &h) {
					t.Fatalf("step error %v, want Halt", err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
			}
			got := ht.d.yields[w.id]
			switch {
			case tc.deferred:
				if got != 5 { // previous 10, empty answer 0
					t.Fatalf("deferred yield %v, want 5", got)
				}
			case tc.name == "committed page":
				read := ht.state("a").Read
				want := (10 + float64(read)) / 2
				if read == 0 || got != want {
					t.Fatalf("page yield %v from read %d, want %v", got, read, want)
				}
			default:
				if got != 10 {
					t.Fatalf("non-page outcome changed yield to %v, want 10", got)
				}
			}
		})
	}
}

func TestHistoryKeepTurnNoteClassification(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{name: "normal end", ctx: context.Background()},
		{name: "ordinary halt", ctx: context.Background(), err: halt(true, "write_failed"), want: false},
		{name: "gate halt", ctx: context.Background(), err: gateRefusal("stop_file"), want: true},
		{name: "source stop", ctx: context.Background(), err: historySourceStop(&history.Pace{Reason: "unit"}), want: true},
		{name: "context", ctx: ctx, err: context.Canceled, want: true},
		{name: "wrapped context", ctx: context.Background(), err: errors.Join(errors.New("write"), context.Canceled), want: true},
	} {
		if got := historyKeepTurnNote(tc.ctx, tc.err); got != tc.want {
			t.Fatalf("%s: keep=%v, want %v", tc.name, got, tc.want)
		}
	}
}

// After a halt that is not an interruption, the turn note is gone: a restart ranks the unfinished chat by its seed
// instead of putting it first. The first run reads only a and fails writing its second page; b has more to give.
func TestHistoryNonInterruptHaltClearsTurnBeforeRestart(t *testing.T) {
	src := &fakeHistory{
		chats: []history.HistoryChat{{ID: "a", Kind: "group", Estimate: 12}, {ID: "b", Kind: "group", Estimate: 500}},
		convs: map[string][]history.SourceMessage{
			"a": historyConv("a", 30, recentStart(30, time.Hour), time.Hour),
			"b": historyConv("b", 30, recentStart(30, time.Hour), time.Hour),
		},
	}
	ht := newHistoryTest(t, src)
	ht.plan(true, map[string]string{"a": "full", "b": "off"})
	writes := 0
	ht.e.writeError = func(context.Context) error {
		writes++
		if writes == 2 {
			return errors.New("unit write failure")
		}
		return nil
	}
	ht.run()
	if turn := readStatus(ht.data)[testSource].Turn; turn != "" {
		t.Fatalf("non-interrupt halt left turn note %q", turn)
	}
	if stop, stopped := readStop(ht.e); !stopped || stop.Code != "write_failed" {
		t.Fatalf("STOP %+v %v", stop, stopped)
	}

	if err := ht.e.RemoveStop(); err != nil {
		t.Fatal(err)
	}
	changeStatus(ht.data, testSource, func(st *sourceStatus) { st.State = "" })
	ht.e.writeError = nil
	ht.plan(true, map[string]string{"a": "full", "b": "full"})
	ht.d.instance = "test-2"
	skip := len(src.queries)
	ht.run()
	if len(src.queries) <= skip {
		t.Fatal("restart read no page")
	}
	if q := src.queries[skip]; q.Chat != "b" {
		t.Fatalf("restart first read %q, want b (stale turn note would choose a)", q.Chat)
	}
}

// A source stop is an interruption: its note survives, and the next run reads that chat first from its saved cursor.
func TestHistorySourceStopKeepsTurnForRestart(t *testing.T) {
	src := &fakeHistory{
		chats: []history.HistoryChat{{ID: "a", Kind: "group", Estimate: 12}, {ID: "b", Kind: "group", Estimate: 500}},
		convs: map[string][]history.SourceMessage{
			"a": historyConv("a", 30, recentStart(30, time.Hour), time.Hour),
			"b": historyConv("b", 30, recentStart(30, time.Hour), time.Hour),
		},
	}
	ht := newHistoryTest(t, src)
	ht.plan(true, map[string]string{"a": "full", "b": "off"})
	src.hook = func(int, history.HistoryQuery) (history.HistoryPage, error, bool) {
		return history.HistoryPage{Pace: &history.Pace{Stop: true, Reason: "unit"}}, nil, true
	}
	ht.run()
	ref := historyHash(ht.d.key, testSource, "a")
	if turn := readStatus(ht.data)[testSource].Turn; turn != ref {
		t.Fatalf("source stop cleared turn note %q, want %q", turn, ref)
	}
	if st := ht.state("a"); st.State != history.HistoryPaused || st.LastError != "source_stop" {
		t.Fatalf("state %+v", st)
	}

	if err := ht.e.RemoveStop(); err != nil {
		t.Fatal(err)
	}
	changeStatus(ht.data, testSource, func(st *sourceStatus) { st.State = "" })
	src.hook = nil
	ht.plan(true, map[string]string{"a": "full", "b": "full"})
	ht.d.instance = "test-2"
	skip := len(src.queries)
	ht.run()
	if len(src.queries) <= skip || src.queries[skip].Chat != "a" {
		t.Fatalf("restart queries %+v, want a first", src.queries[skip:])
	}
}

// Ranking also decides the local history track while remote anchor search and local reads run side by side. The
// low-estimate chat a must not go first merely because the shuffled rotation starts there; b's larger seed wins.
func TestHistoryDualTrackRanksLocalWork(t *testing.T) {
	for seed := range uint64(4) {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			src := &fakeHistory{
				info: history.ArchiveSource{ID: testSource, History: true, HistoryAnchors: true, HistoryFill: "local"},
				chats: []history.HistoryChat{
					{ID: "a", Kind: "group", Estimate: 2},
					{ID: "b", Kind: "group", Estimate: 500},
					{ID: "g", Kind: "group", Estimate: 100},
				},
				convs: map[string][]history.SourceMessage{
					"a": historyConv("a", 30, recentStart(30, time.Hour), time.Hour),
					"b": historyConv("b", 30, recentStart(30, time.Hour), time.Hour),
					"g": historyConv("g", 11, recentStart(11, time.Minute), time.Minute),
				},
			}
			src.convs["g"][5].Mentioned = true
			ht := newHistoryTest(t, src)
			ht.d.rng = mrand.New(mrand.NewPCG(seed, 7))
			ht.cfg.Sources[0].Profile = historyProfileCareful
			noQuiet := history.KBRange{0, 0}
			ht.cfg.Sources[0].QuietPeriodsPerDay = &noQuiet
			days := 3
			ht.selection(func(s *testSelection) {
				s.History = map[string]testHistorySelection{testSource: {BackDays: &days}}
			})
			ht.plan(true, map[string]string{"a": "full", "b": "full", "g": "anchor"})
			cut, end := ht.e.CutoffFor(days), ht.clock.Now()
			writeLegacyAnchorCache(t, ht.data, &historyAnchorsCache{
				Source: testSource, Since: cut,
				Years: []historyAnchorYear{{Year: end.Year(), Since: cut, Until: end,
					Periods: []historyAnchorPeriod{{Since: cut, Until: end}}}},
			})
			anchorCalls := 0
			src.anchorHook = func(history.HistoryAnchorsQuery) (history.HistoryAnchors, error, bool) {
				anchorCalls++
				if anchorCalls >= 8 {
					return history.HistoryAnchors{}, nil, true
				}
				return history.HistoryAnchors{More: true, Next: fmt.Sprintf("p%d", anchorCalls)}, nil, true
			}
			sawDual := false
			src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
				if q.Chat == "a" || q.Chat == "b" {
					sawDual = sawDual || ht.d.dualTrack
				}
				return history.HistoryPage{}, nil, false
			}
			ht.run()
			if !sawDual {
				t.Fatal("a/b were read outside dual-track scheduling")
			}
			var order []string
			for _, q := range src.queries {
				if (q.Chat == "a" || q.Chat == "b") && !slices.Contains(order, q.Chat) {
					order = append(order, q.Chat)
				}
			}
			if !slices.Equal(order, []string{"b", "a"}) {
				t.Fatalf("first local chats %v, want [b a]", order)
			}
		})
	}
}

func TestHistoryStatusUpdateSkipsUnchangedWrite(t *testing.T) {
	data := t.TempDir()
	if err := updateStatus(data, testSource, func(st *sourceStatus) { st.State = "idle" }); err != nil {
		t.Fatal(err)
	}
	path := historyStatusPath(data)
	old := time.Date(2000, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if err := updateStatus(data, testSource, func(st *sourceStatus) { st.State = "idle" }); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Fatalf("unchanged status was rewritten: mtime %v, want %v", info.ModTime(), old)
	}
	if err := updateStatus(data, testSource, func(st *sourceStatus) { st.State = "running" }); err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.ModTime().Equal(old) {
		t.Fatal("changed status was not written")
	}
}
