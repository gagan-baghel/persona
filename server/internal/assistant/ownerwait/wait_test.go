package ownerwait

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestRegisterDecisionGuardsStrongerStates(t *testing.T) {
	now := time.Now().UTC()
	updated := now.Add(-5 * time.Minute)
	if _, ok := RegisterDecision(false, StateUserCheck, updated, now, "ix1"); ok {
		t.Fatal("user_check must not be overwritten")
	}
	if _, ok := RegisterDecision(false, StatePendingReview, updated, now, "ix1"); ok {
		t.Fatal("pending_review must not be overwritten")
	}
	if _, ok := RegisterDecision(false, StateNeedsUser, updated, now, "ix1"); ok {
		t.Fatal("needs_user must not be overwritten")
	}
	if _, ok := RegisterDecision(true, "", updated, now, "ix1"); ok {
		t.Fatal("an existing wait wins over a card wait")
	}
	if _, ok := RegisterDecision(false, "", updated, now, ""); ok {
		t.Fatal("an empty interaction id is no wait")
	}
	work, ok := RegisterDecision(false, "", updated, now, "ix1")
	if !ok || !work.Equal(updated) {
		t.Fatalf("work should inherit UpdatedAt: %v ok=%v", work, ok)
	}
	work, ok = RegisterDecision(false, "", time.Time{}, now, "ix1")
	if !ok || !work.Equal(now) {
		t.Fatalf("zero UpdatedAt falls back to now: %v", work)
	}
}

func TestMatchesAnswerExactCardAndResolution(t *testing.T) {
	ix := proto.Interaction{ID: "ix1", ToolName: "ask_user"}
	answered := proto.Resolution{Answers: map[string]string{"Q": "A"}}
	if !MatchesAnswer("ix1", ix, answered) {
		t.Fatal("the bound card with an answer must clear")
	}
	if MatchesAnswer("ix2", ix, answered) {
		t.Fatal("a different bound id must not clear")
	}
	if MatchesAnswer("ix1", ix, proto.Resolution{Dismiss: true}) {
		t.Fatal("a dismiss must not clear")
	}
	if MatchesAnswer("ix1", ix, proto.Resolution{Cancel: true}) {
		t.Fatal("a cancel must not clear")
	}
	if MatchesAnswer("ix1", ix, proto.Resolution{}) {
		t.Fatal("an empty resolution must not clear")
	}
	otherTool := ix
	otherTool.ToolName = "task_review"
	if MatchesAnswer("ix1", otherTool, answered) {
		t.Fatal("a non-ask_user card must not clear")
	}
	if MatchesAnswer("", ix, answered) {
		t.Fatal("an unbound wait must not clear")
	}
}

func TestLiveCardAwaitsAndSuppression(t *testing.T) {
	if !LiveCardAwaits(proto.Session{State: proto.StateNeedsYou}) {
		t.Fatal("needs_you is a live wait")
	}
	if !LiveCardAwaits(proto.Session{PendingInteractions: 1}) {
		t.Fatal("a pending interaction is a live wait")
	}
	if LiveCardAwaits(proto.Session{State: proto.StateWorking}) {
		t.Fatal("a working session is not itself a card wait")
	}
	for _, st := range []string{StateUserCheck, StatePendingReview, VerdictParked, StateNeedsUser} {
		if !SuppressesRoutine(st) {
			t.Fatalf("%s must suppress routine stalled delivery", st)
		}
	}
	if SuppressesRoutine("") || SuppressesRoutine("rework") {
		t.Fatal("an active/open state must not suppress")
	}
	if got := CardAnswerWakeKey("ix 1"); got != "ask-answer@ix 1" {
		t.Fatalf("wake key %q", got)
	}
}

func TestSuppressesRoutineSignalTruthTable(t *testing.T) {
	// pending_review suppresses only stalled nudges (#32074); stronger waits mute all routine signals;
	// active/open/accepted states mute none.
	cases := []struct {
		state            string
		wantStalled      bool
		wantOtherRoutine bool
	}{
		{StatePendingReview, true, false},
		{StateUserCheck, true, true},
		{VerdictParked, true, true},
		{StateNeedsUser, true, true},
		{"", false, false},
		{"rework", false, false},
		{"accepted", false, false},
	}
	for _, tc := range cases {
		if got := SuppressesRoutineSignal(tc.state, true); got != tc.wantStalled {
			t.Errorf("SuppressesRoutineSignal(%q, stalled=true) = %v, want %v", tc.state, got, tc.wantStalled)
		}
		if got := SuppressesRoutineSignal(tc.state, false); got != tc.wantOtherRoutine {
			t.Errorf("SuppressesRoutineSignal(%q, stalled=false) = %v, want %v", tc.state, got, tc.wantOtherRoutine)
		}
	}
}

func TestFreshCheckFollowUpReminds(t *testing.T) {
	quiet := proto.Session{} // no needs-you state and no pending interaction: the live-card predicate is false
	carded := proto.Session{State: proto.StateNeedsYou}
	pendingCard := proto.Session{PendingInteractions: 1}
	for _, state := range []string{StateUserCheck, StatePendingReview} {
		if !FreshCheckWork(state) {
			t.Fatalf("%s is a #22485 fresh-check backstop state", state)
		}
		if !FreshCheckFollowUpReminds(state, quiet) {
			t.Fatalf("%s with no pending card must remind the supervisor", state)
		}
		if FreshCheckFollowUpReminds(state, carded) {
			t.Fatalf("%s with a needs-you card must stay silent", state)
		}
		if FreshCheckFollowUpReminds(state, pendingCard) {
			t.Fatalf("%s with a pending interaction card must stay silent", state)
		}
	}
	// Parked/needs_user/empty/rework are owned by other wait paths, so the fresh-work backstop must not fire there.
	for _, state := range []string{VerdictParked, StateNeedsUser, "", "rework", "accepted"} {
		if FreshCheckWork(state) || FreshCheckFollowUpReminds(state, quiet) {
			t.Fatalf("state %q is outside the fresh-check backstop", state)
		}
	}
}

func TestClipReason(t *testing.T) {
	got := ClipReason("  one   line\nwith newline  ")
	if got != "one line with newline" {
		t.Fatalf("one-line clip = %q", got)
	}
	long := strings.Repeat("a", 300)
	// textfmt.Clip keeps 200 runes and appends one ellipsis, matching the root's existing clip(..., 200) behavior.
	if got := len([]rune(ClipReason(long))); got > 201 {
		t.Fatalf("reason not clipped to 200 runes plus ellipsis: %d", got)
	}
}
