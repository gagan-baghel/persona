package models

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestPurposeHealthSlidingWindowThresholds(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	book := PurposeHealthBook{Now: func() time.Time { return now }}
	key := PurposeHealthKey{Purpose: "kb.project", Provider: "launcher.primary", Model: "synthetic-a"}

	// Below minSamples (9/9 failures = 100%): circuit stays closed.
	for i := range 9 {
		book.Record(key, fmt.Errorf("upstream 500 #%d", i), false, 0, false, nil)
	}
	if got, _ := book.Acquire(key); got != purposeRoutePrimary {
		t.Fatalf("below minSamples: acquire = %v, want primary", got)
	}
	if book.IsTripped(key) {
		t.Fatal("circuit tripped below minSamples")
	}

	// Reset with a clean key for exact boundary tests: 2/10 = 20% stays closed; 4/20 = 20% stays closed.
	keyBoundary := PurposeHealthKey{Purpose: "agent.title", Provider: "launcher.primary", Model: "synthetic-b"}
	for range 8 {
		book.Record(keyBoundary, nil, false, 0, false, nil)
	}
	for range 2 {
		book.Record(keyBoundary, errors.New("upstream 502"), false, 0, false, nil)
	}
	if book.IsTripped(keyBoundary) {
		t.Fatal("circuit tripped at exact 20% (2/10)")
	}
	for range 8 {
		book.Record(keyBoundary, nil, false, 0, false, nil)
	}
	for range 2 {
		book.Record(keyBoundary, errors.New("upstream 502"), false, 0, false, nil)
	}
	if book.IsTripped(keyBoundary) {
		t.Fatal("circuit tripped at exact 20% (4/20)")
	}

	// Sliding window eviction: 16 successes + 4 failures (20%), then 1 more success evicts oldest success,
	// leaving 4/20; then 1 failure evicts oldest success, giving 5/20 = 25% -> TRIPS OPEN.
	book.Record(keyBoundary, nil, false, 0, false, nil)
	if book.IsTripped(keyBoundary) {
		t.Fatal("circuit tripped at 4/20 after success")
	}
	book.Record(keyBoundary, errors.New("upstream 504"), false, 0, false, nil)
	if !book.IsTripped(keyBoundary) {
		t.Fatal("circuit did not trip at 5/20 = 25%")
	}
	snap := book.PurposeSnapshot(keyBoundary.Purpose, keyBoundary.Provider, keyBoundary.Model)
	if snap == nil || snap.State != assistantwire.PurposeCircuitOpen || snap.WindowCalls != 20 || snap.WindowFailures != 5 {
		t.Fatalf("unexpected snapshot after trip: %+v", snap)
	}
	if snap.FailureRate != 0.25 {
		t.Fatalf("failure rate = %v, want 0.25", snap.FailureRate)
	}
	if got, _ := book.Acquire(keyBoundary); got != purposeRouteFallback {
		t.Fatalf("open circuit acquire = %v, want fallback", got)
	}
}

func TestPurposeHealthIgnoresContextCanceled(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	book := PurposeHealthBook{Now: func() time.Time { return now }}
	key := PurposeHealthKey{Purpose: "info.tag", Provider: "launcher.primary", Model: "synthetic-c"}

	// 15 caller cancellations must never count as calls or failures and never trip the circuit.
	for range 15 {
		book.Record(key, fmt.Errorf("aborted: %w", context.Canceled), false, 0, false, nil)
	}
	if book.IsTripped(key) {
		t.Fatal("context.Canceled tripped circuit")
	}
	if snaps := book.Snapshots(key.Purpose); len(snaps) != 0 {
		t.Fatalf("context.Canceled recorded samples: %+v", snaps)
	}

	// Trip the circuit with 3/10 real failures (30%), advance past cooldown, start half-open probe, cancel probe.
	for range 7 {
		book.Record(key, nil, false, 0, false, nil)
	}
	for range 3 {
		book.Record(key, errors.New("upstream timeout"), false, 0, false, nil)
	}
	if !book.IsTripped(key) {
		t.Fatal("expected circuit open at 3/10")
	}
	now = now.Add(PurposeCircuitCooldown)
	got, tok := book.Acquire(key)
	if got != PurposeRouteProbe || tok == 0 {
		t.Fatalf("after cooldown acquire = (%v, %d), want (probe, >0)", got, tok)
	}
	// While probe is in flight, another caller routes to fallback (never a second probe).
	if got, _ := book.Acquire(key); got != purposeRouteFallback {
		t.Fatalf("concurrent acquire during probe = %v, want fallback", got)
	}
	// Canceling the probe with matching token releases probing cleanly so the next call can probe immediately.
	book.Record(key, context.Canceled, true, tok, false, nil)
	if got, tok2 := book.Acquire(key); got != PurposeRouteProbe || tok2 <= tok {
		t.Fatalf("acquire after canceled probe = (%v, %d), want (probe, >%d)", got, tok2, tok)
	}
}

func TestPurposeCircuitAlertDeduplicationAndHalfOpenRecovery(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	var emitted []assistantwire.PurposeHealthAlert
	book := PurposeHealthBook{
		Now:           func() time.Time { return now },
		Cooldown:      15 * time.Minute,
		AlertCooldown: 30 * time.Minute,
		OnAlert: func(a assistantwire.PurposeHealthAlert) {
			emitted = append(emitted, a)
		},
	}
	key := PurposeHealthKey{Purpose: "kb.compress", Provider: "launcher.primary", Model: "synthetic-d"}

	// Trip with 7 ok + 3 failed = 30%.
	for range 7 {
		book.Record(key, nil, false, 0, false, nil)
	}
	for range 3 {
		book.Record(key, errors.New("upstream 500"), false, 0, false, nil)
	}
	if len(emitted) != 1 {
		t.Fatalf("initial trip alerts = %d, want 1", len(emitted))
	}

	// Degraded passthrough failures within alertCooldown must be suppressed, not spammed.
	now = now.Add(5 * time.Minute)
	for range 4 {
		book.Record(key, errors.New("still failing"), false, 0, true, nil)
	}
	if len(emitted) != 1 {
		t.Fatalf("alerts within cooldown = %d, want 1", len(emitted))
	}

	// At t+15m, half-open probe fails -> re-opens circuit, still inside 30m alertCooldown (suppressed).
	now = now.Add(10 * time.Minute)
	got, tok := book.Acquire(key)
	if got != PurposeRouteProbe {
		t.Fatalf("at +15m acquire = %v, want probe", got)
	}
	book.Record(key, errors.New("probe 503"), true, tok, false, nil)
	if len(emitted) != 1 {
		t.Fatalf("alerts at +15m = %d, want 1 (deduplicated)", len(emitted))
	}
	if got, _ := book.Acquire(key); got != purposeRouteFallback {
		t.Fatalf("immediately after failed probe acquire = %v, want fallback", got)
	}

	// At t+30m, next half-open probe also fails -> alertCooldown reached, emits 2nd alert with Suppressed == 5.
	now = now.Add(15 * time.Minute)
	got, tok = book.Acquire(key)
	if got != PurposeRouteProbe {
		t.Fatalf("at +30m acquire = %v, want probe", got)
	}
	book.Record(key, errors.New("probe 503 again"), true, tok, false, nil)
	if len(emitted) != 2 {
		t.Fatalf("alerts at +30m = %d, want 2", len(emitted))
	}
	if emitted[1].Suppressed != 5 {
		t.Fatalf("suppressed count = %d, want 5", emitted[1].Suppressed)
	}

	// At t+45m, half-open probe succeeds -> circuit closes, window resets, traffic returns to primary.
	now = now.Add(15 * time.Minute)
	got, tok = book.Acquire(key)
	if got != PurposeRouteProbe {
		t.Fatalf("at +45m acquire = %v, want probe", got)
	}
	book.Record(key, nil, true, tok, false, nil)
	if book.IsTripped(key) {
		t.Fatal("circuit remained tripped after successful half-open probe")
	}
	if got, _ := book.Acquire(key); got != purposeRoutePrimary {
		t.Fatalf("after recovery acquire = %v, want primary", got)
	}
	snap := book.PurposeSnapshot(key.Purpose, key.Provider, key.Model)
	if snap == nil || snap.State != assistantwire.PurposeCircuitClosed || snap.WindowCalls != 1 || snap.WindowFailures != 0 || snap.RecoveredAt.IsZero() {
		t.Fatalf("post-recovery snapshot = %+v", snap)
	}
}

func TestPurposeCircuitProbeGenerationTokenAndPanicRelease(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	book := PurposeHealthBook{
		Now:          func() time.Time { return now },
		Cooldown:     15 * time.Minute,
		ProbeTimeout: 5 * time.Minute,
	}
	key := PurposeHealthKey{Purpose: "kb.project", Provider: "launcher.primary", Model: "m-token"}

	// Trip open.
	for range 10 {
		book.Record(key, errors.New("500"), false, 0, false, nil)
	}
	// Advance past cooldown -> Probe A gets token1.
	now = now.Add(15 * time.Minute)
	dec1, tok1 := book.Acquire(key)
	if dec1 != PurposeRouteProbe || tok1 == 0 {
		t.Fatalf("probe A acquire = (%v, %d)", dec1, tok1)
	}

	// Probe A hangs past probeTimeout -> Probe B gets token2.
	now = now.Add(5 * time.Minute)
	dec2, tok2 := book.Acquire(key)
	if dec2 != PurposeRouteProbe || tok2 <= tok1 {
		t.Fatalf("probe B acquire = (%v, %d), want token > %d", dec2, tok2, tok1)
	}

	// Late cancellation of Probe A (tok1) MUST NOT release Probe B's active probe slot!
	book.Record(key, context.Canceled, true, tok1, false, nil)
	if dec3, _ := book.Acquire(key); dec3 != purposeRouteFallback {
		t.Fatalf("stale probe A cancel unlocked probe B slot: acquire = %v, want fallback", dec3)
	}

	// Probe B succeeds and closes circuit; then stale Probe A returns failure -> MUST NOT re-open circuit!
	book.Record(key, nil, true, tok2, false, nil)
	if book.IsTripped(key) {
		t.Fatal("circuit not closed after probe B succeeded")
	}
	book.Record(key, errors.New("late probe A 504"), true, tok1, false, nil)
	if book.IsTripped(key) {
		t.Fatal("late failed probe A re-opened circuit already closed by probe B")
	}

	// Panic cleanup test: if underlying ai.Client.Chat panics mid-probe, WithPanicCleanup releases probe immediately!
	for range 10 {
		book.Record(key, errors.New("500"), false, 0, false, nil)
	}
	now = now.Add(15 * time.Minute)
	decP, tokP := book.Acquire(key)
	if decP != PurposeRouteProbe {
		t.Fatalf("expected probe before panic, got %v", decP)
	}
	panicClient := ai.NewRun(ai.Config{Model: "m-token"}, func(context.Context, ai.Request) (ai.Reply, error) {
		panic("synthetic transport panic")
	}).WithPanicCleanup(func() {
		book.ReleaseProbe(key, tokP)
	})
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic to propagate")
			}
		}()
		_, _ = panicClient.Complete(context.Background(), "", "hi", 8)
	}()
	// Probe slot MUST be released immediately (next acquire gets a fresh probe without waiting 5m!).
	if decAfter, tokAfter := book.Acquire(key); decAfter != PurposeRouteProbe || tokAfter <= tokP {
		t.Fatalf("after panic acquire = (%v, %d), want immediate probe > %d", decAfter, tokAfter, tokP)
	}
}

func TestPurposeCircuitConcurrentRace(t *testing.T) {
	var (
		clockMu sync.Mutex
		now     = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	)
	book := PurposeHealthBook{
		Now: func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		},
	}
	keys := []PurposeHealthKey{
		{Purpose: "kb.project", Provider: "launcher.a", Model: "m1"},
		{Purpose: "agent.title", Provider: "launcher.a", Model: "m2"},
		{Purpose: "info.tag", Provider: "launcher.b", Model: "m3"},
	}
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 60 {
				key := keys[(id+i)%len(keys)]
				dec, tok := book.Acquire(key)
				switch dec {
				case PurposeRouteProbe:
					if i%2 == 0 {
						book.Record(key, nil, true, tok, false, nil)
					} else {
						book.Record(key, errors.New("probe fail"), true, tok, false, nil)
					}
				case purposeRouteFallback:
					book.NoteFallbackRouted(key, "launcher.backup/m-ok", nil)
					_, _, _ = book.AcquireFallback(key)
					_ = book.IsTripped(key)
				default:
					if i%3 == 0 {
						book.Record(key, errors.New("boom"), false, 0, false, nil)
					} else if i%7 == 0 {
						book.Record(key, context.Canceled, false, 0, false, nil)
					} else {
						book.Record(key, nil, false, 0, false, nil)
					}
				}
				if i%10 == 0 {
					clockMu.Lock()
					now = now.Add(5 * time.Minute)
					clockMu.Unlock()
					_ = book.Snapshots("")
					_ = book.RecentAlerts("")
					_ = book.PurposeSnapshot(key.Purpose, key.Provider, key.Model)
				}
			}
		}(g)
	}
	wg.Wait()
}
