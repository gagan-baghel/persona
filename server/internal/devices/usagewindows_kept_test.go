package devices

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// keptSource is one online machine whose answer says used% of a weekly window; a closed gate makes it answer at once,
// an open one makes it wait until the gate is closed.
type keptSource struct {
	asked atomic.Int32
	used  atomic.Int64
	gate  atomic.Pointer[chan struct{}]
	now   time.Time
}

func (k *keptSource) source() usageSource {
	return usageSource{id: "m1", online: true, ask: func(ctx context.Context) (proto.UsageSnapshot, error) {
		k.asked.Add(1)
		if g := k.gate.Load(); g != nil {
			select {
			case <-*g:
			case <-ctx.Done():
				return proto.UsageSnapshot{}, ctx.Err()
			}
		}
		win := []proto.UsageWindow{uw("7d", 10080, float64(k.used.Load()), k.now.Add(time.Hour))}
		return proto.UsageSnapshot{Enabled: true, Accounts: []proto.UsageNodeAccount{{UsageAccount: proto.UsageAccount{Provider: "codex", Name: "Codex", SampledAt: k.now, Windows: win}}}}, nil
	}}
}

func usedOf(t *testing.T, got []proto.UsageAccount) float64 {
	t.Helper()
	if len(got) != 1 || len(got[0].Windows) != 1 {
		t.Fatalf("want one account with one window: %+v", got)
	}
	return got[0].Windows[0].UsedPercent
}

// mergedAt waits until the hub's merged answer is the one built at at (a background poll landed).
func mergedAt(t *testing.T, u *usageWindowsHub, at time.Time) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		u.mu.Lock()
		done := u.at.Equal(at) && u.loading == nil
		u.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no merged answer built at %v", at)
		}
		time.Sleep(time.Millisecond) // sleep-ok: the background poll signals nothing when it lands; wait for its merged answer
	}
}

// The apps poll every minute and the merged answer stands for usageHubFresh (30 s), so nearly every poll found it
// expired and waited for the machines. Within usageHubKept the route's read answers with it at once, polls in the
// background (once, however many read meanwhile), and the next read has the new numbers.
func TestUsageReadAnswersAKeptAnswerAtOnceAndRefreshesIt(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	k := &keptSource{now: now}
	k.used.Store(12)
	src := []usageSource{k.source()}
	var u usageWindowsHub
	if got := u.read(context.Background(), src, now); usedOf(t, got) != 12 || k.asked.Load() != 1 {
		t.Fatalf("first read: %+v asked %d", got, k.asked.Load())
	}

	gate := make(chan struct{})
	k.gate.Store(&gate)
	k.used.Store(34)
	later := now.Add(usageHubFresh + time.Second)
	for i := range 3 {
		answered := make(chan []proto.UsageAccount, 1)
		go func() { answered <- u.read(context.Background(), src, later) }()
		select {
		case got := <-answered:
			if usedOf(t, got) != 12 {
				t.Fatalf("read %d: want the kept answer, got %+v", i, got)
			}
		case <-time.After(3 * time.Second):
			close(gate)
			t.Fatalf("read %d waited for the machines", i)
		}
	}
	close(gate)
	mergedAt(t, &u, later)
	if n := k.asked.Load(); n != 2 {
		t.Errorf("reads of a kept answer asked the machine %d times in all, want 2 (one refresh)", n)
	}
	if got := u.read(context.Background(), src, later.Add(time.Second)); usedOf(t, got) != 34 {
		t.Errorf("the read after the refresh: %+v", got)
	}
	if n := k.asked.Load(); n != 2 {
		t.Errorf("a fresh answer asked again: %d", n)
	}
}

// An answer as old as usageHubKept waits up to usageHubReadWait so healthy machines return fresh data after idle;
// an invalidated answer returns cached data immediately and refreshes online machines in the background.
func TestUsageReadWaitsWhenTheKeptAnswerIsTooOld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now().Truncate(time.Second)
		k := &keptSource{now: now}
		k.used.Store(12)
		src := []usageSource{k.source()}
		var u usageWindowsHub
		if got := u.read(context.Background(), src, now); usedOf(t, got) != 12 || k.asked.Load() != 1 {
			t.Fatalf("first read: %+v asked %d", got, k.asked.Load())
		}

		// Healthy machine answering promptly past usageHubKept returns fresh data immediately.
		k.used.Store(34)
		old := now.Add(usageHubKept)
		if got := u.read(context.Background(), src, old); usedOf(t, got) != 34 || k.asked.Load() != 2 {
			t.Fatalf("an answer usageHubKept old was handed out: %+v asked %d", got, k.asked.Load())
		}

		// A healthy machine answering within usageHubReadWait (500ms < 1s) still returns fresh data.
		gate := make(chan struct{})
		k.gate.Store(&gate)
		k.used.Store(45)
		go func() {
			<-time.After(usageHubReadWait / 2)
			close(gate)
		}()
		older := old.Add(usageHubKept)
		start := time.Now()
		got := u.read(context.Background(), src, older)
		if elapsed := time.Since(start); elapsed != usageHubReadWait/2 {
			t.Fatalf("read waited %v for 500ms healthy machine, want %v", elapsed, usageHubReadWait/2)
		}
		if usedOf(t, got) != 45 || k.asked.Load() != 3 {
			t.Fatalf("healthy machine within read wait: %+v asked %d", got, k.asked.Load())
		}

		// After invalidate(): returns cached answer immediately without waiting, and triggers one background refresh.
		u.invalidate()
		gate2 := make(chan struct{})
		k.gate.Store(&gate2)
		k.used.Store(56)
		startInv := time.Now()
		inv := u.read(context.Background(), src, older.Add(time.Second))
		if d := time.Since(startInv); d != 0 {
			close(gate2)
			t.Fatalf("read after invalidate waited %v, want immediate return", d)
		}
		if usedOf(t, inv) != 45 {
			close(gate2)
			t.Fatalf("read after invalidate: want cached 45, got %+v", inv)
		}
		close(gate2)
		synctest.Wait()
		if got := u.read(context.Background(), src, older.Add(2*time.Second)); usedOf(t, got) != 56 || k.asked.Load() != 4 {
			t.Fatalf("after invalidated refresh: %+v asked %d", got, k.asked.Load())
		}
	})
}

// The route reads through read, not poll: a kept answer comes back from GET /api/v1/usage/windows while the
// machines are asked behind it.
func TestUsageWindowsRouteAnswersAKeptAnswer(t *testing.T) {
	h := newTestDevices(t)
	at := time.Now().Add(-usageHubFresh - 5*time.Second)
	h.usageWin.mu.Lock()
	h.usageWin.merged = []proto.UsageAccount{{ID: "kept", Provider: "claude", Name: "Kept seat"}}
	h.usageWin.at = at
	h.usageWin.mu.Unlock()
	mux := h.Handler(http.NotFoundHandler())
	get := func() string {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/usage/windows", nil))
		return w.Body.String()
	}
	if body := get(); !strings.Contains(body, `"name":"Kept seat"`) {
		t.Fatalf("the kept answer was not handed out: %s", body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.usageWin.mu.Lock()
		done := h.usageWin.at.After(at) && h.usageWin.loading == nil
		h.usageWin.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no refresh behind the kept answer")
		}
		time.Sleep(time.Millisecond) // sleep-ok: the refresh behind the kept answer signals nothing when it lands; wait for its result
	}
	if body := get(); strings.Contains(body, "Kept seat") {
		t.Errorf("the refreshed answer (no machines, no gateways) still has the kept seat: %s", body)
	}
}

// Regression: gateway and balance polls call invalidate() every 5 minutes. An unresponsive online machine must not make
// GET /api/v1/usage/windows wait usageHubAsk (8s) synchronously; read returns cached machine data merged with the updated
// gateway/balance data at once and refreshes machines in the background.
func TestUsageReadDoesNotWaitForUnresponsiveMachineAfterInvalidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now().Truncate(time.Second)
		k := &keptSource{now: now}
		k.used.Store(12)
		src := []usageSource{k.source()}

		var gwUsed atomic.Int64
		gwUsed.Store(40)
		u := usageWindowsHub{
			gateways: func(at time.Time) []proto.UsageAccount {
				return []proto.UsageAccount{{
					Provider:  "claude",
					Name:      "Relay seat",
					Sources:   []string{"Relay"},
					SampledAt: at,
					Windows:   []proto.UsageWindow{uw("5h", 300, float64(gwUsed.Load()), at.Add(time.Hour))},
				}}
			},
		}

		first := u.read(context.Background(), src, now)
		if len(first) != 2 {
			t.Fatalf("first read: want 2 accounts (machine + gateway), got %+v", first)
		}

		// Machine stops responding; gateway updates and invalidates the merged cache.
		gate := make(chan struct{})
		k.gate.Store(&gate)
		k.used.Store(34)
		gwUsed.Store(75)
		u.invalidate()

		t1 := now.Add(time.Minute)
		start := time.Now()
		got := u.read(context.Background(), src, t1)
		elapsed := time.Since(start)
		if elapsed != 0 {
			close(gate)
			t.Fatalf("read after invalidate waited %v for unresponsive machine (want immediate cached return)", elapsed)
		}

		var gotMachine, gotGW float64
		for _, a := range got {
			if a.Local {
				gotMachine = a.Windows[0].UsedPercent
			} else if len(a.Sources) > 0 {
				gotGW = a.Windows[0].UsedPercent
			}
		}
		if gotMachine != 12 || gotGW != 75 {
			close(gate)
			t.Fatalf("read after invalidate: want cached machine=12 and fresh gateway=75, got machine=%v gw=%v (%+v)", gotMachine, gotGW, got)
		}

		// A concurrent read while the background refresh is still blocked must also return immediately without a second ask.
		start2 := time.Now()
		got2 := u.read(context.Background(), src, t1.Add(time.Second))
		if d := time.Since(start2); d != 0 {
			close(gate)
			t.Fatalf("second read while background refresh blocked waited %v", d)
		}
		var got2Machine, got2GW float64
		for _, a := range got2 {
			if a.Local {
				got2Machine = a.Windows[0].UsedPercent
			} else if len(a.Sources) > 0 {
				got2GW = a.Windows[0].UsedPercent
			}
		}
		if got2Machine != 12 || got2GW != 75 {
			close(gate)
			t.Fatalf("second read after invalidate: want cached machine=12 and fresh gateway=75, got machine=%v gw=%v (%+v)", got2Machine, got2GW, got2)
		}

		synctest.Wait()
		if n := k.asked.Load(); n != 2 {
			close(gate)
			t.Fatalf("asked machine %d times, want 2 (initial + one background refresh)", n)
		}

		close(gate)
		synctest.Wait()

		refreshed := u.read(context.Background(), src, t1.Add(2*time.Second))
		gotMachine = 0
		for _, a := range refreshed {
			if a.Local {
				gotMachine = a.Windows[0].UsedPercent
			}
		}
		if gotMachine != 34 {
			t.Fatalf("read after background refresh landed: want machine=34, got %v (%+v)", gotMachine, refreshed)
		}
	})
}

// Regression: once a cached answer is older than usageHubKept (3m), read waits at most usageHubReadWait (1s) instead of
// usageHubAsk (8s) when a machine is unresponsive, returning fresh answers from responsive machines merged with cached
// answers from slow ones (and dropping expired windows) while the slow machine finishes in the background.
func TestUsageReadDoesNotWaitForUnresponsiveMachinePastKeptAge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now().Truncate(time.Second)
		var fastUsed atomic.Int64
		fastUsed.Store(12)
		fast := usageSource{id: "fast", online: true, ask: func(context.Context) (proto.UsageSnapshot, error) {
			win := []proto.UsageWindow{uw("5h", 300, float64(fastUsed.Load()), now.Add(time.Hour))}
			return proto.UsageSnapshot{Enabled: true, Accounts: []proto.UsageNodeAccount{{UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now, Windows: win,
			}}}}, nil
		}}

		hung := &keptSource{now: now}
		hung.used.Store(20)
		src := []usageSource{fast, hung.source()}
		var u usageWindowsHub
		if got := u.read(context.Background(), src, now); len(got) != 2 {
			t.Fatalf("first read: want 2 accounts, got %+v", got)
		}

		gate := make(chan struct{})
		hung.gate.Store(&gate)
		fastUsed.Store(34)
		hung.used.Store(55)

		old := now.Add(usageHubKept + time.Minute)
		start := time.Now()
		got := u.read(context.Background(), src, old)
		elapsed := time.Since(start)
		if elapsed != usageHubReadWait {
			close(gate)
			t.Fatalf("read past usageHubKept waited %v, want %v for unresponsive machine", elapsed, usageHubReadWait)
		}

		var gotFast, gotHung float64
		for _, a := range got {
			switch a.Provider {
			case "claude":
				gotFast = a.Windows[0].UsedPercent
			case "codex":
				gotHung = a.Windows[0].UsedPercent
			}
		}
		if gotFast != 34 || gotHung != 20 {
			close(gate)
			t.Fatalf("read past usageHubKept: want fresh fast=34 and cached hung=20, got fast=%v hung=%v (%+v)", gotFast, gotHung, got)
		}

		// Follow-up read while the hung machine is still timing out returns immediately without starting a second refresh.
		start2 := time.Now()
		got2 := u.read(context.Background(), src, old.Add(2*time.Second))
		if d := time.Since(start2); d != 0 {
			close(gate)
			t.Fatalf("follow-up read while background refresh blocked waited %v", d)
		}
		var got2Fast, got2Hung float64
		for _, a := range got2 {
			switch a.Provider {
			case "claude":
				got2Fast = a.Windows[0].UsedPercent
			case "codex":
				got2Hung = a.Windows[0].UsedPercent
			}
		}
		if got2Fast != 34 || got2Hung != 20 {
			close(gate)
			t.Fatalf("follow-up read past usageHubKept: want fast=34 hung=20, got fast=%v hung=%v (%+v)", got2Fast, got2Hung, got2)
		}

		close(gate)
		synctest.Wait()

		if n := hung.asked.Load(); n != 2 {
			t.Fatalf("asked hung machine %d times, want 2", n)
		}
		refreshed := u.read(context.Background(), src, old.Add(3*time.Second))
		gotHung = 0
		for _, a := range refreshed {
			if a.Provider == "codex" {
				gotHung = a.Windows[0].UsedPercent
			}
		}
		if gotHung != 55 {
			t.Fatalf("read after background refresh landed: want hung=55, got %v (%+v)", gotHung, refreshed)
		}

		// Past the windows' reset time: timed-out re-merge drops expired windows instead of serving them.
		gate2 := make(chan struct{})
		hung.gate.Store(&gate2)
		expired := now.Add(2 * time.Hour)
		startExp := time.Now()
		gotExp := u.read(context.Background(), src, expired)
		if d := time.Since(startExp); d != usageHubReadWait {
			close(gate2)
			t.Fatalf("expired read waited %v, want %v", d, usageHubReadWait)
		}
		if len(gotExp) != 0 {
			close(gate2)
			t.Fatalf("expired windows should be dropped on re-merge, got %+v", gotExp)
		}
		close(gate2)
		synctest.Wait()
	})
}

// Regression: even on a cold start (no cached answer yet), one unresponsive machine must not stall read for the full
// usageHubAsk (8s); read returns responsive machines within usageHubReadWait (1s) while the slow machine finishes behind.
func TestUsageReadColdStartDoesNotWaitFullAskOnUnresponsiveMachine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now().Truncate(time.Second)
		fast := usageSource{id: "fast", online: true, ask: func(context.Context) (proto.UsageSnapshot, error) {
			win := []proto.UsageWindow{uw("7d", 10080, 25, now.Add(time.Hour))}
			return proto.UsageSnapshot{Enabled: true, Accounts: []proto.UsageNodeAccount{{UsageAccount: proto.UsageAccount{
				Provider: "codex", Name: "Codex", SampledAt: now, Windows: win,
			}}}}, nil
		}}
		release := make(chan struct{})
		var hungAsked atomic.Int32
		hung := usageSource{id: "hung", online: true, ask: func(ctx context.Context) (proto.UsageSnapshot, error) {
			hungAsked.Add(1)
			select {
			case <-release:
				return proto.UsageSnapshot{}, context.DeadlineExceeded
			case <-ctx.Done():
				return proto.UsageSnapshot{}, ctx.Err()
			}
		}}
		src := []usageSource{fast, hung}
		var u usageWindowsHub

		start := time.Now()
		got := u.read(context.Background(), src, now)
		elapsed := time.Since(start)
		if elapsed != usageHubReadWait {
			close(release)
			t.Fatalf("cold read waited %v, want %v for unresponsive machine", elapsed, usageHubReadWait)
		}
		if usedOf(t, got) != 25 {
			close(release)
			t.Fatalf("cold read did not return responsive machine's data: %+v", got)
		}

		// Subsequent read while the hung machine is still timing out in the background returns immediately.
		start2 := time.Now()
		got2 := u.read(context.Background(), src, now.Add(2*time.Second))
		if d := time.Since(start2); d != 0 {
			close(release)
			t.Fatalf("follow-up read during in-flight cold refresh waited %v", d)
		}
		if usedOf(t, got2) != 25 {
			close(release)
			t.Fatalf("follow-up read: %+v", got2)
		}

		close(release)
		synctest.Wait()
		if n := hungAsked.Load(); n != 1 {
			t.Fatalf("hung machine asked %d times, want 1", n)
		}
	})
}

// Canceling the caller's context during the bounded wait returns early without aborting the in-flight background
// refresh or prematurely marking the cache as polled.
func TestUsageReadCanceledContextReturnsEarlyWithoutStoppingRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now().Truncate(time.Second)
		k := &keptSource{now: now}
		k.used.Store(42)
		gate := make(chan struct{})
		k.gate.Store(&gate)
		src := []usageSource{k.source()}
		var u usageWindowsHub

		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()

		start := time.Now()
		got := u.read(ctx, src, now)
		if elapsed := time.Since(start); elapsed != 200*time.Millisecond {
			close(gate)
			t.Fatalf("canceled cold read waited %v, want 200ms", elapsed)
		}
		if len(got) != 0 {
			close(gate)
			t.Fatalf("canceled cold read before any machine answered: want empty, got %+v", got)
		}

		// A second caller while the same refresh is still running waits up to usageHubReadWait and receives the fresh
		// answer once the machine finishes (proving the first caller's cancel neither aborted refresh nor set polled).
		go func() {
			<-time.After(300 * time.Millisecond)
			close(gate)
		}()
		start2 := time.Now()
		got2 := u.read(context.Background(), src, now.Add(200*time.Millisecond))
		if elapsed := time.Since(start2); elapsed != 300*time.Millisecond {
			t.Fatalf("second caller waited %v, want 300ms", elapsed)
		}
		if usedOf(t, got2) != 42 {
			t.Fatalf("second caller after canceled first read: want 42, got %+v", got2)
		}
		if n := k.asked.Load(); n != 1 {
			t.Fatalf("machine asked %d times, want 1 (shared refresh survived caller cancel)", n)
		}
	})
}

// While a manual Refresh now is running (up to 90s), cached reads return immediately—even past usageHubKept or after
// invalidate—and a cold read caps its wait at usageHubReadWait instead of waiting for Refresh now.
func TestUsageReadDuringManualRefreshDoesNotBlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now().Truncate(time.Second)
		k := &keptSource{now: now}
		k.used.Store(12)
		src := []usageSource{k.source()}

		var gwUsed atomic.Int64
		gwUsed.Store(40)
		u := usageWindowsHub{
			gateways: func(at time.Time) []proto.UsageAccount {
				return []proto.UsageAccount{{
					Provider:  "claude",
					Name:      "Relay seat",
					Sources:   []string{"Relay"},
					SampledAt: at,
					Windows:   []proto.UsageWindow{uw("5h", 300, float64(gwUsed.Load()), at.Add(time.Hour))},
				}}
			},
		}
		if got := u.read(context.Background(), src, now); len(got) != 2 {
			t.Fatalf("initial read: %+v", got)
		}

		gate := make(chan struct{})
		k.gate.Store(&gate)
		k.used.Store(88)
		doneManual := make(chan error, 1)
		go func() {
			_, err := u.refreshNow(context.Background(), src)
			doneManual <- err
		}()
		synctest.Wait()

		// Past usageHubKept while manual refresh is in flight: returns immediately with cached machine data.
		old := now.Add(usageHubKept + time.Minute)
		start := time.Now()
		got := u.read(context.Background(), src, old)
		if d := time.Since(start); d != 0 {
			close(gate)
			t.Fatalf("read past usageHubKept during manual refresh waited %v", d)
		}
		var gotOldMachine, gotOldGW float64
		for _, a := range got {
			if a.Local {
				gotOldMachine = a.Windows[0].UsedPercent
			} else if len(a.Sources) > 0 {
				gotOldGW = a.Windows[0].UsedPercent
			}
		}
		if gotOldMachine != 12 || gotOldGW != 40 {
			close(gate)
			t.Fatalf("read during manual refresh: want machine=12 gw=40, got machine=%v gw=%v (%+v)", gotOldMachine, gotOldGW, got)
		}

		// Invalidated during manual refresh: still returns immediately with updated gateway data.
		gwUsed.Store(75)
		u.invalidate()
		startInv := time.Now()
		inv := u.read(context.Background(), src, old.Add(time.Second))
		if d := time.Since(startInv); d != 0 {
			close(gate)
			t.Fatalf("invalidated read during manual refresh waited %v", d)
		}
		var gotMachine, gotGW float64
		for _, a := range inv {
			if a.Local {
				gotMachine = a.Windows[0].UsedPercent
			} else if len(a.Sources) > 0 {
				gotGW = a.Windows[0].UsedPercent
			}
		}
		if gotMachine != 12 || gotGW != 75 {
			close(gate)
			t.Fatalf("invalidated read during manual refresh: want machine=12 gw=75, got machine=%v gw=%v", gotMachine, gotGW)
		}

		close(gate)
		if err := <-doneManual; err != nil {
			t.Fatalf("manual refresh failed: %v", err)
		}
		if n := k.asked.Load(); n != 2 {
			t.Fatalf("machine asked %d times, want 2 (initial + manual refresh)", n)
		}

		// Cold start during an in-flight manual refresh caps read's wait at usageHubReadWait, returns current in-memory
		// sources (gateways/responsive machines), and leaves u.merged nil so poll() still waits for Refresh now to finish.
		cold := usageWindowsHub{
			gateways: func(at time.Time) []proto.UsageAccount {
				return []proto.UsageAccount{{
					Provider:  "claude",
					Name:      "Relay seat",
					Sources:   []string{"Relay"},
					SampledAt: at,
					Windows:   []proto.UsageWindow{uw("5h", 300, 40, at.Add(time.Hour))},
				}}
			},
		}
		kCold := &keptSource{now: now}
		kCold.used.Store(60)
		gateCold := make(chan struct{})
		kCold.gate.Store(&gateCold)
		coldSrc := []usageSource{kCold.source()}
		doneCold := make(chan error, 1)
		go func() {
			_, err := cold.refreshNow(context.Background(), coldSrc)
			doneCold <- err
		}()
		synctest.Wait()

		startCold := time.Now()
		gotCold := cold.read(context.Background(), coldSrc, now)
		if d := time.Since(startCold); d != usageHubReadWait {
			close(gateCold)
			t.Fatalf("cold read during manual refresh waited %v, want %v", d, usageHubReadWait)
		}
		if len(gotCold) != 1 || gotCold[0].Local || len(gotCold[0].Sources) == 0 || gotCold[0].Windows[0].UsedPercent != 40 {
			close(gateCold)
			t.Fatalf("cold read during manual refresh: want gateway-only 40, got %+v", gotCold)
		}

		// Scheduler's poll() must still wait for the cold-start manual refresh rather than taking the partial fallback.
		polledCh := make(chan []proto.UsageAccount, 1)
		go func() {
			polledCh <- cold.poll(context.Background(), coldSrc, now.Add(2*time.Second))
		}()
		synctest.Wait()
		select {
		case early := <-polledCh:
			close(gateCold)
			t.Fatalf("poll() during cold-start manual refresh returned early with partial data: %+v", early)
		default:
		}

		close(gateCold)
		if err := <-doneCold; err != nil {
			t.Fatalf("cold manual refresh failed: %v", err)
		}
		polled := <-polledCh
		var polledMachine, polledGW float64
		for _, a := range polled {
			if a.Local {
				polledMachine = a.Windows[0].UsedPercent
			} else if len(a.Sources) > 0 {
				polledGW = a.Windows[0].UsedPercent
			}
		}
		if polledMachine != 60 || polledGW != 40 {
			t.Fatalf("poll() after cold-start manual refresh: want machine=60 gw=40, got machine=%v gw=%v (%+v)", polledMachine, polledGW, polled)
		}
		if n := kCold.asked.Load(); n != 1 {
			t.Fatalf("cold machine asked %d times, want 1", n)
		}
	})
}

// When a node disables collection (Enabled: false) and answers during a bounded wait while a sibling machine is
// unresponsive, its cached accounts are dropped immediately without waiting usageHubAsk for the unresponsive sibling.
func TestUsageReadDropsDisabledMachineDuringBoundedWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now().Truncate(time.Second)
		var m1Enabled atomic.Bool
		m1Enabled.Store(true)
		m1 := usageSource{id: "m1", online: true, ask: func(context.Context) (proto.UsageSnapshot, error) {
			if !m1Enabled.Load() {
				return proto.UsageSnapshot{Enabled: false}, nil
			}
			win := []proto.UsageWindow{uw("5h", 300, 15, now.Add(time.Hour))}
			return proto.UsageSnapshot{Enabled: true, Accounts: []proto.UsageNodeAccount{{UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now, Windows: win,
			}}}}, nil
		}}

		m2 := &keptSource{now: now}
		m2.used.Store(30)
		m2Src := m2.source()
		m2Src.id = "m2"
		src := []usageSource{m1, m2Src}
		var u usageWindowsHub
		if got := u.read(context.Background(), src, now); len(got) != 2 {
			t.Fatalf("initial read: want 2 accounts, got %+v", got)
		}

		// m1 turns collection off and answers immediately; m2 becomes unresponsive.
		m1Enabled.Store(false)
		gate := make(chan struct{})
		m2.gate.Store(&gate)

		old := now.Add(usageHubKept + time.Minute)
		start := time.Now()
		got := u.read(context.Background(), src, old)
		if d := time.Since(start); d != usageHubReadWait {
			close(gate)
			t.Fatalf("read waited %v, want %v", d, usageHubReadWait)
		}
		if len(got) != 1 || got[0].Provider != "codex" || got[0].Windows[0].UsedPercent != 30 {
			close(gate)
			t.Fatalf("expected disabled m1 dropped and cached m2 kept, got %+v", got)
		}

		close(gate)
		synctest.Wait()
		after := u.read(context.Background(), src, old.Add(2*time.Second))
		if len(after) != 1 || after[0].Provider != "codex" {
			t.Fatalf("after background refresh: expected only m2, got %+v", after)
		}
	})
}
