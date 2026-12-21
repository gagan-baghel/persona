package ownerwait

import (
	"testing"
	"time"
)

// These pin the ① fix at the component level: the stall clock must not count intervals the task spends waiting for
// the owner (user_check verification or a needs_user decision). The observed failure grew Minutes 369 -> 591 while the
// state was the owner's.
func TestIntervalDiscountsOwnerWaitStates(t *testing.T) {
	now := time.Date(2026, 12, 14, 3, 45, 0, 0, time.UTC)
	moved := now.Add(-591 * time.Minute)

	t.Run("accepted user_check counts only with the flag", func(t *testing.T) {
		if !CountsAsWait(VerdictAccepted, true) {
			t.Fatal("accepted+UserCheck must be an owner wait")
		}
		if CountsAsWait(VerdictAccepted, false) {
			t.Fatal("plain accepted is Agent work, not an owner wait")
		}
		start, end := Interval(VerdictAccepted, true, moved, time.Time{}, time.Time{}, false, StateUserCheck, now, now)
		if !start.Equal(moved) || !end.Equal(now) {
			t.Fatalf("current user_check interval = %v..%v, want %v..%v", start, end, moved, now)
		}
	})

	t.Run("needs_user current interval ends at now", func(t *testing.T) {
		decisionAt := moved.Add(10 * time.Minute)
		start, end := Interval(VerdictNeedsUser, false, decisionAt, time.Time{}, time.Time{}, false, StateNeedsUser, now, now)
		if !start.Equal(decisionAt) || !end.Equal(now) {
			t.Fatalf("needs_user interval = %v..%v", start, end)
		}
	})

	t.Run("closed interval ends at the next review", func(t *testing.T) {
		checkAt := moved
		reopenedAt := moved.Add(300 * time.Minute)
		start, end := Interval(VerdictAccepted, true, checkAt, time.Time{}, reopenedAt, true, "", now, now)
		if !start.Equal(checkAt) || !end.Equal(reopenedAt) {
			t.Fatalf("closed interval = %v..%v, want %v..%v", start, end, checkAt, reopenedAt)
		}
	})

	t.Run("reopened without a later review is bounded by UpdatedAt", func(t *testing.T) {
		checkAt := moved
		reopenWrite := moved.Add(300 * time.Minute)
		start, end := Interval(VerdictAccepted, true, checkAt, time.Time{}, time.Time{}, false, "", reopenWrite, now)
		if !start.Equal(checkAt) || !end.Equal(reopenWrite) {
			t.Fatalf("reopened interval = %v..%v, want end %v", start, end, reopenWrite)
		}
	})

	t.Run("parked uses ParkEndedAt then UpdatedAt then next review", func(t *testing.T) {
		at := moved
		ended := moved.Add(12 * time.Minute)
		if s, e := Interval(VerdictParked, false, at, ended, time.Time{}, false, "", now, now); !s.Equal(at) || !e.Equal(ended) {
			t.Fatalf("park end stamp not honored: %v..%v", s, e)
		}
		next := moved.Add(40 * time.Minute)
		if _, e := Interval(VerdictParked, false, at, time.Time{}, next, true, "", now, now); !e.Equal(next) {
			t.Fatalf("park should end at next review: %v", e)
		}
	})

	t.Run("non-wait verdict yields zero interval", func(t *testing.T) {
		if s, _ := Interval("rework", false, moved, time.Time{}, time.Time{}, false, "", now, now); !s.IsZero() {
			t.Fatal("a rework review must not be discounted")
		}
	})
}
