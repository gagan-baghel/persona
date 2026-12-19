package taskapp

import "testing"

// A worker may attach a command watch while its delivery is in pending_review: that state is the
// supervisor's review turn, not an owner hold. needs_user and user_check keep refusing.
func TestOwnerDecisionHeldStates(t *testing.T) {
	cases := []struct {
		state string
		want  bool
	}{
		{reviewPendingState, false},
		{"needs_user", true},
		{UserCheckState, true},
		{"parked", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := OwnerDecisionHeld(tc.state); got != tc.want {
			t.Errorf("OwnerDecisionHeld(%q) = %v, want %v", tc.state, got, tc.want)
		}
	}
}

// The older OwnerActionHeld still treats pending_review as held for the other callers that must
// not install a competing park during a review.
func TestOwnerActionHeldStillIncludesPendingReview(t *testing.T) {
	if !OwnerActionHeld(reviewPendingState) {
		t.Fatal("pending_review must remain action-held for generic park admission")
	}
	if !OwnerActionHeld("needs_user") || !OwnerActionHeld(UserCheckState) {
		t.Fatal("owner states must remain action-held")
	}
}
