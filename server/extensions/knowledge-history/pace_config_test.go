package kbhistory

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

// The paces kb.history's profiles and overrides in manager.json give (the assistant's TestHistoryConfigFromManagerJSON
// reads the file): a profile's defaults with the overrides over them, and slow_factor stretching every interval and
// rest. Moved here with the import (#14407).
func TestPaceFromManagerJSON(t *testing.T) {
	var h history.KBHistory
	raw := `{"enabled":true,"sources":{"zeta":{"profile":"standard","needs_search_index":false,"interval_seconds":[4,9]},"alpha":{"page_limit":5,"quiet_hours":2}}}`
	if err := json.Unmarshal([]byte(raw), &h); err != nil {
		t.Fatal(err)
	}
	z, a := PaceFor(h.Sources[0]), PaceFor(h.Sources[1])
	if z.Profile != "standard" || z.Interval != (history.KBRange{4, 9}) || h.Sources[0].SearchIndexNeeded() {
		t.Fatalf("zeta %+v", z)
	}
	if a.Profile != "careful" || a.PageLimit != 5 || a.QuietHours != (history.KBRange{2, 2}) || !h.Sources[1].SearchIndexNeeded() {
		t.Fatalf("alpha %+v", a)
	}
	// slow_factor stretches every interval and rest.
	var two history.KBHistory
	if err := json.Unmarshal([]byte(`{"sources":{"x":{"profile":"standard","slow_factor":2}}}`), &two); err != nil {
		t.Fatal(err)
	}
	if p := PaceFor(two.Sources[0]); p.Interval != (history.KBRange{6, 16}) || p.Rest != (history.KBRange{4, 20}) {
		t.Fatalf("slow factor %+v", p)
	}
}

func TestNullStatusJSON(t *testing.T) {
	data := t.TempDir()
	statusPath := historyStatusPath(data)
	if err := os.MkdirAll(filepath.Dir(statusPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statusPath, []byte("null\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readStatus(data); got == nil {
		t.Fatal("readStatus returned nil map for null status.json")
	}
	changeStatus(data, "lark", func(st *sourceStatus) {
		st.State = "running"
	})
	if got := readStatus(data)["lark"].State; got != "running" {
		t.Fatalf("changeStatus after null status.json: got %q, want running", got)
	}

}

func TestSourceVerySlowThreshold(t *testing.T) {
	var cfg history.KBHistory
	if err := json.Unmarshal([]byte(`{"sources":{"alpha":{"very_slow_ms":12000},"beta":{}}}`), &cfg); err != nil {
		t.Fatal(err)
	}
	src := cfg.Sources[0]
	if PaceFor(cfg.Sources[1]).VerySlow != 5*time.Second || localPaceFor(src).VerySlow != 15*time.Second {
		t.Fatal("override leaked to another source or the implicit local track")
	}
	ht := newHistoryTest(t, &fakeHistory{})
	now := ht.d.now()
	pc := newHistoryPacer(PaceFor(src), ht.d.rng, time.UTC, now, time.Time{})
	for _, seconds := range []time.Duration{6, 8, 12} {
		if v := pc.observe("history", "ok", seconds*time.Second, now); v.verySlow {
			t.Fatalf("%d seconds: %+v", seconds, v)
		}
	}
	if v := pc.observe("history", "ok", 12001*time.Millisecond, now); !v.verySlow || v.rest != 30*time.Minute || v.stop.Code != "" || v.note.Args["limit"] != "12000" {
		t.Fatalf("first breach: %+v", v)
	}
	if v := pc.observe("history", "ok", 13*time.Second, now.Add(31*time.Minute)); v.stop.Code != "very_slow_twice" {
		t.Fatalf("second breach: %+v", v)
	}
	pc.baseline[historyImageMethod] = 5 * time.Second
	if v := pc.observe(historyImageMethod, "ok", 14*time.Second, now.Add(32*time.Minute)); v.verySlow {
		t.Fatal("image baseline floor lost")
	}
}

func TestVerySlowReloadAtGate(t *testing.T) {
	ht := newHistoryTest(t, &fakeHistory{})
	ht.plan(true, nil)
	d := ht.d
	d.source = testSource
	pc := newHistoryPacer(PaceFor(ht.cfg.Sources[0]), d.rng, time.UTC, d.now(), time.Time{})
	d.remotePacer = pc
	if v := pc.observe("history", "ok", 6*time.Second, d.now()); !v.verySlow {
		t.Fatal("expected default threshold")
	}
	watch := pc.watchUntil
	for _, ms := range []int64{12000, 0} {
		ht.cfg.Sources[0].VerySlowMS = ms
		if err := d.gate(context.Background()); err != nil {
			t.Fatal(err)
		}
		if pc.watchUntil != watch || pc.pace.VerySlow != time.Duration(max(ms, 5000))*time.Millisecond {
			t.Fatalf("reload %d: threshold %v, watch %v", ms, pc.pace.VerySlow, pc.watchUntil)
		}
	}
	if v := pc.observe("history", "ok", 8*time.Second, d.now().Add(31*time.Minute)); v.stop.Code != "very_slow_twice" {
		t.Fatalf("reload cleared watch: %+v", v)
	}
}

func TestSlowFloorReloadAtGate(t *testing.T) {
	ht := newHistoryTest(t, &fakeHistory{})
	ht.plan(true, nil)
	d := ht.d
	d.source = testSource
	src := &ht.cfg.Sources[0]
	src.SlowFloorMS = 4000
	pc := newHistoryPacer(PaceFor(*src), d.rng, time.UTC, d.now(), time.Time{})
	d.remotePacer = pc
	if PaceFor(history.KBHistorySource{}).SlowFloor != 2*time.Second || localPaceFor(*src).SlowFloor != historyLocalSlowFloor {
		t.Fatal("floor leaked to another source or the implicit local track")
	}
	if v := pc.observe("history", "ok", 3*time.Second, d.now()); v.slow {
		t.Fatal("source floor ignored")
	}
	for _, ms := range []int64{1000, 0} {
		src.SlowFloorMS = ms
		if err := d.gate(context.Background()); err != nil {
			t.Fatal(err)
		}
		v := pc.observe("history", "ok", 1500*time.Millisecond, d.now())
		if v.slow != (ms != 0) || pc.mult != 2 {
			t.Fatalf("floor %d: %+v, multiplier %v", ms, v, pc.mult)
		}
	}
}

func TestDeferredPacing(t *testing.T) {
	ht := newHistoryTest(t, &fakeHistory{})
	now := ht.d.now()
	pc := newHistoryPacer(historyProfile(historyProfileCareful), ht.d.rng, time.UTC, now, time.Time{})
	left := pc.batchLeft
	for range historyBaselineCalls {
		pc.observe("history", "deferred", time.Millisecond, now)
		pc.observe("history", "ok", time.Second, now)
	}
	if pc.batchLeft != left-2*historyBaselineCalls || pc.baseline["history"] != time.Second || pc.observe("history", "ok", 2500*time.Millisecond, now).slow {
		t.Fatalf("batch %d, baseline %v", pc.batchLeft, pc.baseline)
	}
	for i := 1; i <= 3; i++ {
		v := pc.observe("history", "deferred", 4*time.Second, now)
		if !v.slow || (i == 3 && (v.note.Code != "slow_repeated" || v.rest == 0)) {
			t.Fatalf("slow %d: %+v", i, v)
		}
	}
	pc.observe("history", "deferred", 6*time.Second, now)
	if v := pc.observe("history", "deferred", 6*time.Second, now.Add(31*time.Minute)); v.stop.Code != "very_slow_twice" {
		t.Fatalf("watch: %+v", v)
	}
}

func TestRemotePaceRecovery(t *testing.T) {
	ht := newHistoryTest(t, &fakeHistory{})
	now := ht.d.now()
	fresh := func() *historyPacer {
		return newHistoryPacer(historyProfile(historyProfileCareful), ht.d.rng, time.UTC, now, time.Time{})
	}
	pc := fresh()
	pc.mult = pc.maxMult()
	for i := 1; i <= 275; i++ {
		pc.observe("history", "ok", time.Second, now)
		if (i < 25 && pc.mult != 10) || (i == 25 && pc.mult != 8) || (i < 275 && pc.mult <= 1) || (i == 275 && pc.mult != 1) {
			t.Fatalf("call %d: multiplier %v", i, pc.mult)
		}
	}
	pc.mult = 10
	data, err := json.Marshal(pc.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	var ps historyPaceState
	if err := json.Unmarshal(data, &ps); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		idle       time.Duration
		mult, want float64
	}{
		{2*time.Hour - time.Second, 10, 10}, {2 * time.Hour, 10, 8}, {24 * time.Hour, 10, 8}, {2 * time.Hour, 1.1, 1},
	} {
		ps.Mult = tc.mult
		restored := fresh()
		restored.restore(ps, now.Add(tc.idle))
		again := fresh()
		again.restore(restored.snapshot(), now.Add(tc.idle))
		if restored.mult != tc.want || again.mult != tc.want {
			t.Fatalf("%+v: got %v then %v", tc, restored.mult, again.mult)
		}
	}
	var legacy historyPaceState
	if err := json.Unmarshal([]byte(`{"mult":10}`), &legacy); err != nil {
		t.Fatal(err)
	}
	old := fresh()
	old.restore(legacy, now)
	if old.mult != 10 {
		t.Fatalf("legacy multiplier %v", old.mult)
	}
}

// Existing duration-only cases model ordinary calls without a large payload.
func (pc *historyPacer) observe(method, result string, d time.Duration, now time.Time) historyVerdict {
	return pc.observeCall(method, result, 0, false, d, now)
}

func TestSteadyProfile(t *testing.T) {
	var cfg history.KBHistory
	if err := json.Unmarshal([]byte(`{"sources":{"alpha":{"profile":"steady"}}}`), &cfg); err != nil {
		t.Fatal(err)
	}
	want := historyPace{
		Profile: "steady", Interval: history.KBRange{1.5, 3.5}, Skew: 1.5,
		LongInterval: history.KBRange{6, 12}, LongChance: 0.03,
		Batch: history.KBRange{100, 200}, Rest: history.KBRange{1.5, 4.5},
		SwitchPages: history.KBRange{20, 200}, ImageInterval: history.KBRange{3, 8}, PageLimit: 90,
		NormalRun: 15, RecoverFactor: 0.8, IntervalCap: time.Minute,
		SlowFloor: 4 * time.Second, VerySlow: 10 * time.Second, SlowRest: history.KBRange{300, 600},
		VerySlowRest: 15 * time.Minute, VerySlowWatch: 30 * time.Minute,
	}
	if p := PaceFor(cfg.Sources[0]); p != want {
		t.Fatalf("steady = %+v, want %+v", p, want)
	}
	for _, name := range []string{"", "careful", "standard", "steady", "unknown"} {
		src := history.KBHistorySource{Profile: name, PageLimit: 23}
		if localPaceFor(src).PageLimit != 200 || PaceFor(src).PageLimit != 23 {
			t.Fatalf("page limit leaked across tracks for %q", name)
		}
	}
	for _, limit := range []int{23, 250} {
		if got := localPaceFor(history.KBHistorySource{Profile: "local", PageLimit: limit}).PageLimit; got != min(limit, 200) {
			t.Fatalf("explicit local page limit = %d", got)
		}
	}
}

func TestHistoryPayloadThresholds(t *testing.T) {
	ht := newHistoryTest(t, &fakeHistory{})
	now := ht.d.now()
	for _, tc := range []struct {
		method, result     string
		items              int
		slowMS, verySlowMS int
	}{
		{"history", "ok", 0, 4000, 10000},
		{"history", "ok", 50, 4000, 10000},
		{"history", "ok", 51, 4080, 10200},
		{"history", "ok", 90, 7200, 18000},
		{"history", "ok", 200, 10000, 25000},
		{"history", "deferred", 100, 4000, 10000},
		{"history", "error", 100, 4000, 10000},
		{"history", "paced", 100, 4000, 10000},
		{"history", "timeout", 100, 4000, 10000},
		{"history", "unreadable", 100, 4000, 10000},
		{"history_anchors", "ok", 100, 4000, 10000},
		{historyImageMethod, "ok", 100, 4000, 10000},
	} {
		for _, ms := range []int{tc.slowMS, tc.slowMS + 1, tc.verySlowMS, tc.verySlowMS + 1} {
			pc := newHistoryPacer(historyProfile("steady"), ht.d.rng, time.UTC, now, time.Time{})
			v := pc.observeCall(tc.method, tc.result, tc.items, false, time.Duration(ms)*time.Millisecond, now)
			if v.slow != (ms > tc.slowMS) || v.verySlow != (ms > tc.verySlowMS) || (v.slow && pc.mult != 2) {
				t.Fatalf("%+v at %d ms: %+v, multiplier %v", tc, ms, v, pc.mult)
			}
		}
	}
	pc := newHistoryPacer(historyProfile("steady"), ht.d.rng, time.UTC, now, time.Time{})
	pc.pace.VerySlow = 20 * time.Second
	if v := pc.observeCall("history", "ok", 100, false, 30*time.Second, now); v.verySlow {
		t.Fatal("threshold must be exclusive")
	}
	if v := pc.observeCall("history", "ok", 100, false, 31*time.Second, now); !v.verySlow || v.rest != 15*time.Minute || v.note.Args["limit"] != "30000" {
		t.Fatalf("scaled cap: %+v", v)
	}
	if v := pc.observeCall("history", "ok", 100, false, 31*time.Second, now.Add(44*time.Minute)); v.stop.Code != "very_slow_twice" {
		t.Fatalf("watch lost: %+v", v)
	}
}

func TestSteadyBaselineAndBackoff(t *testing.T) {
	ht := newHistoryTest(t, &fakeHistory{})
	now := ht.d.now()
	pc := newHistoryPacer(historyProfile("steady"), ht.d.rng, time.UTC, now, time.Time{})
	left := pc.batchLeft
	for range historyBaselineCalls {
		pc.observeCall("history", "ok", 1, true, time.Millisecond, now)
		pc.observeCall("history", "ok", 100, false, 4*time.Second, now)
	}
	if pc.baseline["history"] != 2*time.Second || pc.batchLeft != left-2*historyBaselineCalls {
		t.Fatalf("baseline %v, batch %d", pc.baseline, pc.batchLeft)
	}
	if v := pc.observeCall("history", "ok", 100, false, 12*time.Second, now); v.slow {
		t.Fatal("learned baseline was not scaled")
	}
	for _, want := range []float64{2, 4, 8} {
		v := pc.observeCall("history", "ok", 1, true, 7*time.Second, now)
		if pc.mult != want || (want == 8 && (v.note.Code != "slow_repeated" || v.rest < 5*time.Minute || v.rest > 10*time.Minute)) {
			t.Fatalf("multiplier %v, want %v: %+v", pc.mult, want, v)
		}
	}
	for range 15 {
		pc.observeCall("history", "ok", 50, false, time.Second, now)
	}
	if pc.mult != 6.4 {
		t.Fatalf("recovery multiplier %v", pc.mult)
	}
}

func TestSteadyPageLimitsAndReload(t *testing.T) {
	ht, w, _ := proofFixture(t)
	// Keep the entire sequence in one baseline day.
	ht.clock.t = ht.clock.Now().Truncate(24 * time.Hour).Add(12 * time.Hour)
	d := ht.d
	src := &ht.cfg.Sources[0]
	src.Profile, src.PageLimit = "steady", 0
	d.remotePacer = newHistoryPacer(PaceFor(*src), d.rng, time.UTC, d.now(), time.Time{})
	d.localPacer = newHistoryPacer(localPaceFor(*src), d.rng, time.UTC, d.now(), time.Time{})
	ht.src.took = 6 * time.Second
	ht.src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
		return history.HistoryPage{Messages: make([]history.SourceMessage, 100)}, nil, true
	}
	for _, tc := range []struct {
		q        history.HistoryQuery
		override int
		fill     string
		want     int
	}{
		{history.HistoryQuery{Around: "1", Limit: 1}, 0, "", 1},
		{history.HistoryQuery{Around: "1", Limit: 60}, 0, "", 60},
		{history.HistoryQuery{Around: "1"}, 0, "", 50},
		{history.HistoryQuery{Before: "2"}, 0, "", 90},
		{history.HistoryQuery{After: "2"}, 0, "", 90},
		{history.HistoryQuery{}, 0, "", 90},
		{history.HistoryQuery{Around: "1"}, 25, "", 25},
		{history.HistoryQuery{}, 250, "", 200},
		{history.HistoryQuery{}, 0, "", 90},
		{history.HistoryQuery{Around: "1"}, 25, "local", 200},
	} {
		src.PageLimit, d.info.HistoryFill = tc.override, tc.fill
		_, c, err := d.page(context.Background(), w, tc.q)
		if err != nil || c.err != nil {
			t.Fatalf("%+v: %v %v", tc, err, c.err)
		}
		if got := ht.src.queries[len(ht.src.queries)-1].Limit; got != tc.want {
			t.Fatalf("%+v: limit %d", tc, got)
		}
		if tc.want == 1 && len(c.pacer.samples["history"]) != 0 {
			t.Fatal("point read entered samples")
		}
		if c.pacer.mult != 1 {
			t.Fatal("actual response size was ignored")
		}
	}
	if got := d.remotePacer.samples["history"]; len(got) != 8 || got[0] != 3*time.Second {
		t.Fatalf("remote samples %v", got)
	}
}

func TestSteadySourceSignals(t *testing.T) {
	for _, tc := range []struct {
		name string
		pace *history.Pace
		err  error
		stop string
	}{
		{"429", nil, &testWireError{Code: "rate_limited"}, ""},
		{"retry", &history.Pace{RetryAfterMS: 60000}, nil, ""},
		{"stop", &history.Pace{Stop: true}, nil, "source_stop"},
		{"timeout", nil, context.DeadlineExceeded, "call_timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ht, w, st := proofFixture(t)
			d := ht.d
			src := &ht.cfg.Sources[0]
			src.Profile, src.PageLimit = "steady", 0
			d.info.HistoryFill = "ephemeral"
			d.localPacer = newHistoryPacer(localPaceFor(*src), d.rng, time.UTC, d.now(), time.Time{})
			d.remotePacer = newHistoryPacer(PaceFor(*src), d.rng, time.UTC, d.now(), time.Time{})
			ht.src.hook = func(_ int, q history.HistoryQuery) (history.HistoryPage, error, bool) {
				return history.HistoryPage{Messages: make([]history.SourceMessage, 100), LocalOnly: true, Pace: tc.pace}, tc.err, true
			}
			ctx := context.Background()
			page, c, err := d.page(ctx, w, history.HistoryQuery{})
			start := d.now()
			handled, _, err := d.answered(ctx, ht.e, w, st, page, c, err, nil)
			if c.pacer != d.remotePacer || !handled || len(d.remotePacer.samples["history"]) != 0 || len(ht.src.queries) != 1 {
				t.Fatal("response bypassed safety handling")
			}
			if tc.stop != "" {
				h, ok := err.(*Halt)
				if !ok || !h.stop || h.why.Code != tc.stop {
					t.Fatalf("stop: %v", err)
				}
			} else if err != nil || !d.now().After(start) || (tc.pace != nil && d.now().Sub(start) < time.Minute) {
				t.Fatalf("pause: %v %v", d.now().Sub(start), err)
			}
		})
	}
}

func TestLargePageVerySlowOverride(t *testing.T) {
	ht, _, _ := proofFixture(t)
	now := ht.d.now()
	for _, threshold := range []time.Duration{20, 30, 45} {
		p := historyProfile("steady")
		p.VerySlow = threshold * time.Second
		pc := newHistoryPacer(p, ht.d.rng, time.UTC, now, time.Time{})
		at := max(p.VerySlow, 30*time.Second)
		if pc.observeCall("history", "ok", 100, false, at, now).verySlow ||
			!pc.observeCall("history", "ok", 100, false, at+time.Millisecond, now).verySlow {
			t.Fatalf("wrong large-page threshold at %v", at)
		}
	}
}
