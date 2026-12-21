package pushburst

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestClassifyUrgentAndOrdinary(t *testing.T) {
	cases := []struct {
		name           string
		system         bool
		derivedLevel   bool
		kind           string
		effectiveLevel string
		cardID         string
		wantOrd        bool
		wantCard       bool
	}{
		{"hub system alert", true, false, "", "P0", "", false, false},
		{"explicit P0 notify", false, false, "push", "P0", "", false, false},
		{"reply reminder", false, false, "reply", "P0", "", false, false},
		{"decision push", false, false, "decide", "P0", "", false, false},
		{"P0 pending card", false, false, "input", "P0", "ix_1", false, true},
		{"P1 pending card", false, false, "input", "P1", "ix_1", true, true},
		{"derived subscribed P0", false, true, "push", "P0", "", true, false},
		{"ordinary P1 push", false, false, "push", "P1", "", true, false},
		{"ordinary P2 done", false, false, "done", "P2", "", true, false},
		{"water reminder", false, false, "health_water", "P1", "", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotOrd, gotCard := Classify(tc.system, tc.derivedLevel, tc.kind, tc.effectiveLevel, tc.cardID)
			if gotOrd != tc.wantOrd || gotCard != tc.wantCard {
				t.Fatalf("Classify = (%v, %v), want (%v, %v)", gotOrd, gotCard, tc.wantOrd, tc.wantCard)
			}
		})
	}
}

func TestSubjectPrecedence(t *testing.T) {
	if got := Subject("push", "pr-1", "m1", "s1", "ext1"); got != "key:pr-1" {
		t.Fatalf("relatedKey subject = %q, want key:pr-1", got)
	}
	if got := Subject("done", "", "m1", "s1", "ext1"); got != "session:m1\x00s1" {
		t.Fatalf("session subject = %q, want session:m1\\x00s1", got)
	}
	if got := Subject("alert", "", "", "", "github"); got != "ext:github" {
		t.Fatalf("extension subject = %q, want ext:github", got)
	}
	if got := Subject("health_water", "", "", "", ""); got != "kind:health_water" {
		t.Fatalf("kind subject = %q, want kind:health_water", got)
	}
	if got := Subject("", "", "", "", ""); got != "kind:alert" {
		t.Fatalf("fallback subject = %q, want kind:alert", got)
	}
}

func TestLimiterPerSubjectAndPerManagerCaps(t *testing.T) {
	var lim Limiter
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)

	// Per-subject cap (default 3) stops a burst on one subject.
	for i := range DefaultPerSubject {
		if _, ok := lim.Reserve(now, "assistant", "key:pr-1", "", true, false); !ok {
			t.Fatalf("subject push %d refused below cap", i)
		}
	}
	if _, ok := lim.Reserve(now, "assistant", "key:pr-1", "", true, false); ok {
		t.Fatal("subject push above cap was allowed")
	}

	// Another subject for the same manager still has remaining manager budget up to DefaultPerManager (5).
	for i := range DefaultPerManager - DefaultPerSubject {
		if _, ok := lim.Reserve(now, "assistant", fmt.Sprintf("key:other-%d", i), "", true, false); !ok {
			t.Fatalf("other subject push %d refused below manager cap", i)
		}
	}
	if _, ok := lim.Reserve(now, "assistant", "key:fresh", "", true, false); ok {
		t.Fatal("push above manager cap was allowed")
	}

	// Another manager is completely isolated.
	if _, ok := lim.Reserve(now, "other-mgr", "key:pr-1", "", true, false); !ok {
		t.Fatal("other manager was blocked by assistant's burst")
	}

	// Urgent pushes (capOrdinary=false, capCard=false) always pass and never spend ordinary budget.
	if _, ok := lim.Reserve(now, "assistant", "key:pr-1", "", false, false); !ok {
		t.Fatal("urgent push was blocked by ordinary burst")
	}

	// Advancing past DefaultWindow frees the budget.
	later := now.Add(DefaultWindow)
	if _, ok := lim.Reserve(later, "assistant", "key:pr-1", "", true, false); !ok {
		t.Fatal("push after window expiry was refused")
	}
}

func TestLimiterPerCardCapAndClearCard(t *testing.T) {
	var lim Limiter
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)

	// Distinct P0 pending cards never hit the ordinary manager cap.
	for i := range 20 {
		if _, ok := lim.Reserve(now, "assistant", "", fmt.Sprintf("ix_%d", i), false, true); !ok {
			t.Fatalf("distinct P0 card %d was refused", i)
		}
	}

	// Repeated pushes for the same pending card cap at DefaultPerCard (2).
	for i := range DefaultPerCard {
		if _, ok := lim.Reserve(now, "assistant", "", "ix_repeat", false, true); !ok {
			t.Fatalf("same card push %d refused below cap", i)
		}
	}
	if _, ok := lim.Reserve(now, "assistant", "", "ix_repeat", false, true); ok {
		t.Fatal("same card push above cap was allowed")
	}

	// Resolving / withdrawing the card clears its per-card bucket immediately.
	lim.ClearCard("ix_repeat")
	if _, ok := lim.Reserve(now, "assistant", "", "ix_repeat", false, true); !ok {
		t.Fatal("card push after ClearCard was refused")
	}
}

func TestLimiterClearCardPreservesOrdinaryCountForP1Card(t *testing.T) {
	lim := NewLimiter(DefaultWindow, 3, 5, 1, 64)
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)

	if _, ok := lim.Reserve(now, "assistant", "key:p1-card", "ix_p1", true, true); !ok {
		t.Fatal("first P1 card refused")
	}
	if _, ok := lim.Reserve(now, "assistant", "key:p1-card", "ix_p1", true, true); ok {
		t.Fatal("second P1 card exceeded per-card cap")
	}
	lim.ClearCard("ix_p1")
	// Card count cleared, ordinary count (1) preserved: 2 more allowed on this subject (total 3), 4th rejected.
	for i := range 2 {
		if _, ok := lim.Reserve(now, "assistant", "key:p1-card", "", true, false); !ok {
			t.Fatalf("follow-up ordinary push %d refused", i)
		}
	}
	if _, ok := lim.Reserve(now, "assistant", "key:p1-card", "", true, false); ok {
		t.Fatal("4th ordinary push exceeded per-subject cap after ClearCard")
	}
}

func TestLimiterSettleFalseReleasesWithoutAffectingLaterClaims(t *testing.T) {
	lim := NewLimiter(DefaultWindow, 1, 2, 1, 64)
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)

	res, ok := lim.Reserve(now, "assistant", "session:m1\x00s1", "", true, false)
	if !ok {
		t.Fatal("first reservation refused")
	}
	// Undelivered (e.g. short turn filtered out): releasing frees the slot immediately.
	lim.Settle(res, false)

	res2, ok := lim.Reserve(now, "assistant", "session:m1\x00s1", "", true, false)
	if !ok {
		t.Fatal("retry after Settle(false) refused")
	}
	// Stale release of res must not release res2.
	lim.Settle(res, false)
	if _, ok := lim.Reserve(now, "assistant", "session:m1\x00s1", "", true, false); ok {
		t.Fatal("stale Settle(false) cleared newer reservation")
	}
	lim.Settle(res2, true)
}

func TestLimiterMaxEntriesEviction(t *testing.T) {
	lim := NewLimiter(DefaultWindow, 3, 5, 2, 4)
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)

	for i := range 6 {
		if _, ok := lim.Reserve(now.Add(time.Duration(i)*time.Nanosecond), fmt.Sprintf("mgr-%d", i), "key:a", "", true, false); !ok {
			t.Fatalf("mgr-%d refused", i)
		}
	}
	lim.mu.Lock()
	gotEntries, gotHeap := len(lim.byToken), len(lim.queue)
	lim.mu.Unlock()
	if gotEntries != 4 || gotHeap != 4 {
		t.Fatalf("entries=%d heap=%d, want 4/4", gotEntries, gotHeap)
	}
}

func TestLimiterConcurrentBurstRace(t *testing.T) {
	var lim Limiter
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	const workers = 64

	var wg sync.WaitGroup
	start := make(chan struct{})
	var allowedSubject, allowedCard atomic.Int32
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			if res, ok := lim.Reserve(now, "assistant", "key:burst", "", true, false); ok {
				allowedSubject.Add(1)
				lim.Settle(res, true)
			}
			if res, ok := lim.Reserve(now, "assistant", "", "ix_same", false, true); ok {
				allowedCard.Add(1)
				lim.Settle(res, true)
			}
			if i%8 == 0 {
				lim.ClearCard("ix_other")
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if got := allowedSubject.Load(); got != DefaultPerSubject {
		t.Fatalf("concurrent ordinary subject allowed = %d, want %d", got, DefaultPerSubject)
	}
	if got := allowedCard.Load(); got != DefaultPerCard {
		t.Fatalf("concurrent same-card allowed = %d, want %d", got, DefaultPerCard)
	}
}
