package models

import (
	"context"
	"testing"
	"time"
)

func TestCapacityCooldownDeduplicatesMultipleSessionsWithoutPingPongEscalation(t *testing.T) {
	ctx := context.Background()
	comp := New(newHealthCleanupHost(t))
	t0 := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	const errText = "HTTP 503: No capacity available for model gemini-4-neon-high"

	u1, ok1 := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-4-neon-high", "s1", errText, t0, t0.Add(time.Second))
	if !ok1 || !u1.Equal(t0.Add(30*time.Second)) {
		t.Fatalf("s1 first failure = (%v, %v), want (%v, true)", u1, ok1, t0.Add(30*time.Second))
	}

	t1 := t0.Add(time.Second)
	u2, ok2 := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-4-neon-high", "s2", errText, t1, t1)
	wantUntil := t1.Add(60 * time.Second)
	if !ok2 || !u2.Equal(wantUntil) {
		t.Fatalf("s2 second failure = (%v, %v), want (%v, true)", u2, ok2, wantUntil)
	}

	// Polling both failed sessions repeatedly must not ping-pong escalate Failures or refresh RecordedAt.
	for i := 1; i <= 5; i++ {
		pollAt := t0.Add(time.Duration(i*5) * time.Second)
		got1, active1 := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-4-neon-high", "s1", errText, t0, pollAt)
		if !active1 || !got1.Equal(wantUntil) {
			t.Fatalf("poll %d s1 = (%v, %v), want (%v, true)", i, got1, active1, wantUntil)
		}
		got2, active2 := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-4-neon-high", "s2", errText, t1, pollAt)
		if !active2 || !got2.Equal(wantUntil) {
			t.Fatalf("poll %d s2 = (%v, %v), want (%v, true)", i, got2, active2, wantUntil)
		}
	}

	key := capacityCooldownKey{Machine: "l4", Launcher: "agy", Model: "gemini-4-neon-high"}
	comp.health.Mu.Lock()
	entry := comp.health.CapacityCooldowns[key]
	comp.health.Mu.Unlock()
	if entry.Failures != 2 {
		t.Fatalf("entry.Failures = %d, want 2", entry.Failures)
	}
	if !entry.RecordedAt.Equal(t1) {
		t.Fatalf("entry.RecordedAt = %v, want %v (must not be refreshed by duplicate polls)", entry.RecordedAt, t1)
	}

	// After the 60s cooldown expires, stale snapshots of s1 and s2 must not re-open it.
	afterExpiry := t0.Add(70 * time.Second)
	if u, active := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-4-neon-high", "s1", errText, t0, afterExpiry); active {
		t.Fatalf("stale s1 after expiry re-opened cooldown: until=%v", u)
	}
	if u, active := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-4-neon-high", "s2", errText, t1, afterExpiry); active {
		t.Fatalf("stale s2 after expiry re-opened cooldown: until=%v", u)
	}

	// A genuinely new failed turn on s1 within the streak window escalates cleanly to Failures=3 (2m).
	tNew := t0.Add(75 * time.Second)
	u3, ok3 := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-4-neon-high", "s1", errText, tNew, tNew)
	if !ok3 || !u3.Equal(tNew.Add(2*time.Minute)) {
		t.Fatalf("new failure on s1 = (%v, %v), want (%v, true)", u3, ok3, tNew.Add(2*time.Minute))
	}
}

func TestCapacityCooldownClearTombstonePreventsStaleSessionReRecording(t *testing.T) {
	ctx := context.Background()
	comp := New(newHealthCleanupHost(t))
	t0 := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	const errText = "HTTP 503: No capacity available for model gemini-4-neon-high"

	comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "acct-1", "gemini-4-neon-high", "s1", errText, t0, t0)
	comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "acct-1", "gemini-4-neon-high", "s2", errText, t0.Add(time.Second), t0.Add(time.Second))

	// A newer clean reply clears the cooldown at t0+5s.
	clearAt := t0.Add(5 * time.Second)
	comp.ClearModelCapacityCooldown(ctx, "l4", "agy-alias", "acct-1", "gemini-4-neon-high", clearAt)

	if _, cooling := comp.ModelCapacityCooldown(ctx, "l4", "agy", "acct-1", "gemini-4-neon-high", t0.Add(6*time.Second)); cooling {
		t.Fatal("cooldown still active after ClearModelCapacityCooldown")
	}

	// Re-observing older failed sessions (<= clearAt) on the next snapshot must not re-create the cooldown.
	pollAt := t0.Add(7 * time.Second)
	for _, tc := range []struct {
		sid    string
		turnAt time.Time
	}{
		{"s1", t0},
		{"s2", t0.Add(time.Second)},
		{"", clearAt},
	} {
		if u, active := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "acct-1", "gemini-4-neon-high", tc.sid, errText, tc.turnAt, pollAt); active {
			t.Fatalf("stale session %q at %v re-created cleared cooldown: until=%v", tc.sid, tc.turnAt, u)
		}
	}
	if _, cooling := comp.ModelCapacityCooldown(ctx, "l4", "agy", "acct-1", "gemini-4-neon-high", pollAt); cooling {
		t.Fatal("cleared cooldown was re-opened by stale sessions")
	}

	// A genuinely newer failure (> clearAt) starts fresh at Failures=1 (30s).
	tNew := t0.Add(10 * time.Second)
	uNew, active := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "acct-1", "gemini-4-neon-high", "s3", errText, tNew, tNew)
	if !active || !uNew.Equal(tNew.Add(30*time.Second)) {
		t.Fatalf("fresh failure after clear = (%v, %v), want (%v, true)", uNew, active, tNew.Add(30*time.Second))
	}
	// Re-observing pre-clear s1 after s3's fresh failure must not escalate s3 to Failures=2.
	if uStale, activeStale := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "acct-1", "gemini-4-neon-high", "s1", errText, t0, t0.Add(11*time.Second)); !activeStale || !uStale.Equal(uNew) {
		t.Fatalf("pre-clear s1 escalated s3's fresh cooldown: got (%v, %v), want (%v, true)", uStale, activeStale, uNew)
	}

	// Unconditional clear (zero timestamp) removes the entry with no tombstone.
	comp.ClearModelCapacityCooldown(ctx, "l4", "agy", "acct-1", "gemini-4-neon-high", time.Time{})
	uAfterZeroClear, active := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "acct-1", "gemini-4-neon-high", "s1", errText, t0, t0.Add(12*time.Second))
	if !active || !uAfterZeroClear.Equal(t0.Add(30*time.Second)) {
		t.Fatalf("record after zero clear = (%v, %v), want (%v, true)", uAfterZeroClear, active, t0.Add(30*time.Second))
	}
}

func TestCapacityCooldownOutOfOrderTurnsKeepMonotonicUntilAndLastTurnAt(t *testing.T) {
	ctx := context.Background()
	comp := New(newHealthCleanupHost(t))
	t0 := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	const errText = "HTTP 503: No capacity available for model gemini-4-neon-high"

	// Escalate to 5m max with latest failure at t0+20s.
	for i := range 5 {
		ts := t0.Add(time.Duration(i*5) * time.Second) // t0, t0+5, t0+10, t0+15, t0+20
		comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-4-neon-high", "newer", errText, ts, ts)
	}
	wantUntil := t0.Add(20*time.Second + 5*time.Minute)

	// Observing a different session that failed earlier (t0+5s) must not shrink Until or regress LastTurnAt.
	now := t0.Add(25 * time.Second)
	gotUntil, active := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-4-neon-high", "older", errText, t0.Add(5*time.Second), now)
	if !active || !gotUntil.Equal(wantUntil) {
		t.Fatalf("out-of-order earlier failure shrunk Until: got (%v, %v), want (%v, true)", gotUntil, active, wantUntil)
	}

	// A clean reply at t0+10s (< latest failure t0+20s) must NOT clear the active cooldown.
	comp.ClearModelCapacityCooldown(ctx, "l4", "agy", "", "gemini-4-neon-high", t0.Add(10*time.Second))
	if u, cooling := comp.ModelCapacityCooldown(ctx, "l4", "agy", "", "gemini-4-neon-high", now); !cooling || !u.Equal(wantUntil) {
		t.Fatalf("clean reply older than latest failure cleared cooldown: got (%v, %v), want (%v, true)", u, cooling, wantUntil)
	}

	// An already-expired historical failure must return the existing active cooldown without disturbing it.
	key := capacityCooldownKey{Machine: "l4", Launcher: "agy", Model: "gemini-4-neon-high"}
	comp.health.Mu.Lock()
	failuresBefore := comp.health.CapacityCooldowns[key].Failures
	comp.health.Mu.Unlock()

	gotOld, activeOld := comp.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-4-neon-high", "ancient", errText, t0.Add(-10*time.Minute), now)
	if !activeOld || !gotOld.Equal(wantUntil) {
		t.Fatalf("expired historical failure disturbed active cooldown: got (%v, %v), want (%v, true)", gotOld, activeOld, wantUntil)
	}
	comp.health.Mu.Lock()
	failuresAfter := comp.health.CapacityCooldowns[key].Failures
	comp.health.Mu.Unlock()
	if failuresAfter != failuresBefore {
		t.Fatalf("expired historical failure escalated Failures from %d to %d", failuresBefore, failuresAfter)
	}
}
