package taskapp

import (
	"testing"
	"time"
)

func TestScopeChangeReopensVerification(t *testing.T) {
	for _, tc := range []struct {
		name            string
		state           string
		criteriaChanged bool
		contractChanged bool
		want            bool
	}{
		{name: "criteria always reopens", state: "pending_review", criteriaChanged: true, want: true},
		{name: "contract always reopens", state: "pending_review", contractChanged: true, want: true},
		{name: "any change on user_check reopens", state: UserCheckState, want: true},
		{name: "estimate-only edit on user_check reopens", state: UserCheckState, want: true},
		{name: "no criteria/contract change elsewhere stays", state: "pending_review", want: false},
		{name: "estimate-only edit outside user_check stays", state: "pending_review", want: false},
		{name: "other review state with criteria change reopens", state: "needs_user", criteriaChanged: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ScopeChangeReopensVerification(tc.state, tc.criteriaChanged, tc.contractChanged); got != tc.want {
				t.Fatalf("ScopeChangeReopensVerification(%q,%v,%v)=%v want %v",
					tc.state, tc.criteriaChanged, tc.contractChanged, got, tc.want)
			}
		})
	}
}

func TestRestartWorkTime(t *testing.T) {
	base := time.Date(2026, 12, 10, 10, 52, 57, 342284401, time.UTC)
	now := base.Add(2 * time.Minute)

	t.Run("now after anchors is kept", func(t *testing.T) {
		got := RestartWorkTime(now, base, base.Add(time.Second))
		if !got.Equal(now.Truncate(time.Microsecond)) {
			t.Fatalf("got %v, want %v", got, now.Truncate(time.Microsecond))
		}
	})

	t.Run("anchor at now pushes one microsecond past", func(t *testing.T) {
		anchor := now
		got := RestartWorkTime(now, anchor)
		want := anchor.Truncate(time.Microsecond).Add(time.Microsecond)
		if !got.Equal(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		if !got.After(anchor.Truncate(time.Microsecond)) {
			t.Fatal("restart time must be strictly after the anchor")
		}
	})

	t.Run("zero anchors ignored", func(t *testing.T) {
		got := RestartWorkTime(now, time.Time{}, time.Time{})
		if !got.Equal(now.Truncate(time.Microsecond)) {
			t.Fatalf("got %v, want truncated now", got)
		}
	})
}
