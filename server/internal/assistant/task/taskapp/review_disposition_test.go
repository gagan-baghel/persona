package taskapp_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestValidateFollowUpArgs(t *testing.T) {
	tests := []struct {
		name      string
		verdict   string
		scope     string
		followUp  string
		mode      string
		note      string
		reason    string
		wantError string
	}{
		{
			name:    "legacy_unspecified_without_follow_up",
			verdict: "accepted",
			scope:   "Track later",
		},
		{
			name:     "legacy_unspecified_with_follow_up",
			verdict:  "accepted",
			scope:    "Track later",
			followUp: "todo_child",
		},
		{
			name:      "invalid_mode_rejected",
			verdict:   "accepted",
			scope:     "Fix display bug",
			followUp:  "todo_child",
			mode:      "later",
			wantError: "follow_up_mode must be",
		},
		{
			name:      "mode_on_non_accepted_rejected",
			verdict:   "parked",
			scope:     "Fix display bug",
			followUp:  "todo_child",
			mode:      taskapp.FollowUpModeDecide,
			wantError: "apply to accepted only",
		},
		{
			name:      "mode_requires_deferred_scope",
			verdict:   "accepted",
			mode:      taskapp.FollowUpModeDecide,
			wantError: "follow_up_mode requires deferred_scope",
		},
		{
			name:      "decide_requires_follow_up_id",
			verdict:   "accepted",
			scope:     "Decide whether to fix model label bug",
			mode:      taskapp.FollowUpModeDecide,
			wantError: "follow_up_mode decide requires follow_up_todo_id",
		},
		{
			name:      "fix_now_requires_follow_up_id",
			verdict:   "accepted",
			scope:     "Repair model label bug",
			mode:      taskapp.FollowUpModeFixNow,
			wantError: "follow_up_mode fix_now requires follow_up_todo_id",
		},
		{
			name:      "scheduled_requires_follow_up_id",
			verdict:   "accepted",
			scope:     "Re-check after release",
			mode:      taskapp.FollowUpModeScheduled,
			wantError: "follow_up_mode scheduled requires follow_up_todo_id",
		},
		{
			name:      "done_without_follow_up_requires_evidence",
			verdict:   "accepted",
			scope:     "Verify fix",
			mode:      taskapp.FollowUpModeDone,
			wantError: "requires completion evidence",
		},
		{
			name:    "done_without_follow_up_with_note_passes",
			verdict: "accepted",
			scope:   "Verify fix",
			mode:    taskapp.FollowUpModeDone,
			note:    "Resolved and verified in the same run.",
		},
		{
			name:      "dropped_without_follow_up_requires_rationale",
			verdict:   "accepted",
			scope:     "Optional cleanup",
			mode:      taskapp.FollowUpModeDropped,
			wantError: "requires a no-action rationale",
		},
		{
			name:    "dropped_without_follow_up_with_reason_passes",
			verdict: "accepted",
			scope:   "Optional cleanup",
			mode:    taskapp.FollowUpModeDropped,
			reason:  "No follow-up: out of scope for this release.",
		},
		{
			name:     "decide_with_scope_and_id_passes_arg_check",
			verdict:  "accepted",
			scope:    "Decide whether to fix Web model label",
			followUp: "todo_child",
			mode:     taskapp.FollowUpModeDecide,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := taskapp.ValidateFollowUpArgs(tc.verdict, tc.scope, tc.followUp, tc.mode, tc.note, tc.reason)
			if tc.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantError)
			}
		})
	}
}

func TestValidateFollowUpDisposition(t *testing.T) {
	type state struct {
		found, linked, closed, cancelled, failedStart bool
		openDecision, answeredDecision                bool
		activeAgent, hasPlan, activeSup               bool
		scheduleTime, activeParkWait                  bool
	}
	bareOpen := state{found: true, linked: true}

	tests := []struct {
		name      string
		mode      string
		s         state
		wantError string
	}{
		{
			name: "legacy_open_linked_passes",
			mode: "",
			s:    bareOpen,
		},
		{
			name:      "legacy_closed_refused",
			mode:      "",
			s:         state{found: true, linked: true, closed: true},
			wantError: "must be open and linked",
		},
		{
			name:      "unlinked_always_refused",
			mode:      taskapp.FollowUpModeDecide,
			s:         state{found: true, linked: false, openDecision: true},
			wantError: "must be open and linked",
		},
		{
			name:      "decide_refuses_bare_open_inert_todo",
			mode:      taskapp.FollowUpModeDecide,
			s:         bareOpen,
			wantError: "not a bare open to-do",
		},
		{
			name:      "decide_refuses_schedule_only_without_decision",
			mode:      taskapp.FollowUpModeDecide,
			s:         state{found: true, linked: true, scheduleTime: true},
			wantError: "needs_user decision",
		},
		{
			name: "decide_accepts_open_answerable_decision",
			mode: taskapp.FollowUpModeDecide,
			s:    state{found: true, linked: true, openDecision: true},
		},
		{
			name: "decide_accepts_owner_answered_decision",
			mode: taskapp.FollowUpModeDecide,
			s:    state{found: true, linked: true, answeredDecision: true},
		},
		{
			name:      "fix_now_refuses_bare_open_todo",
			mode:      taskapp.FollowUpModeFixNow,
			s:         bareOpen,
			wantError: "not an inert open to-do",
		},
		{
			name: "fix_now_accepts_active_agent",
			mode: taskapp.FollowUpModeFixNow,
			s:    state{found: true, linked: true, activeAgent: true},
		},
		{
			name: "fix_now_accepts_linked_plan",
			mode: taskapp.FollowUpModeFixNow,
			s:    state{found: true, linked: true, hasPlan: true},
		},
		{
			name: "fix_now_accepts_active_supervision",
			mode: taskapp.FollowUpModeFixNow,
			s:    state{found: true, linked: true, activeSup: true},
		},
		{
			name: "fix_now_accepts_completed_repair",
			mode: taskapp.FollowUpModeFixNow,
			s:    state{found: true, linked: true, closed: true},
		},
		{
			name:      "fix_now_refuses_cancelled_todo",
			mode:      taskapp.FollowUpModeFixNow,
			s:         state{found: true, linked: true, closed: true, cancelled: true},
			wantError: "cancelled or failed-start",
		},
		{
			name:      "scheduled_refuses_unscheduled_open_todo",
			mode:      taskapp.FollowUpModeScheduled,
			s:         bareOpen,
			wantError: "not an unscheduled open to-do",
		},
		{
			name: "scheduled_accepts_reminder_or_due_time",
			mode: taskapp.FollowUpModeScheduled,
			s:    state{found: true, linked: true, scheduleTime: true},
		},
		{
			name: "scheduled_accepts_active_park_wait",
			mode: taskapp.FollowUpModeScheduled,
			s:    state{found: true, linked: true, activeParkWait: true},
		},
		{
			name:      "scheduled_refuses_closed_todo",
			mode:      taskapp.FollowUpModeScheduled,
			s:         state{found: true, linked: true, closed: true, scheduleTime: true},
			wantError: "remain open",
		},
		{
			name:      "done_refuses_open_todo",
			mode:      taskapp.FollowUpModeDone,
			s:         bareOpen,
			wantError: "to be completed",
		},
		{
			name:      "done_refuses_cancelled_todo",
			mode:      taskapp.FollowUpModeDone,
			s:         state{found: true, linked: true, closed: true, cancelled: true},
			wantError: "to be completed",
		},
		{
			name: "done_accepts_completed_follow_up",
			mode: taskapp.FollowUpModeDone,
			s:    state{found: true, linked: true, closed: true},
		},
		{
			name:      "dropped_refuses_open_todo",
			mode:      taskapp.FollowUpModeDropped,
			s:         bareOpen,
			wantError: "not left open",
		},
		{
			name: "dropped_accepts_cancelled_follow_up",
			mode: taskapp.FollowUpModeDropped,
			s:    state{found: true, linked: true, closed: true, cancelled: true},
		},
		{
			name: "dropped_accepts_closed_with_owner_decision",
			mode: taskapp.FollowUpModeDropped,
			s:    state{found: true, linked: true, closed: true, answeredDecision: true},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := taskapp.ValidateFollowUpDisposition(
				tc.mode, "todo_parent", "todo_child",
				tc.s.found, tc.s.linked, tc.s.closed, tc.s.cancelled, tc.s.failedStart,
				tc.s.openDecision, tc.s.answeredDecision,
				tc.s.activeAgent, tc.s.hasPlan, tc.s.activeSup,
				tc.s.scheduleTime, tc.s.activeParkWait,
			)
			if tc.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantError)
			}
		})
	}
}

func TestFollowUpDecisionPieceAllowed(t *testing.T) {
	if !taskapp.FollowUpDecisionPieceAllowed(true, false, false, true, true, false, false, true) {
		t.Fatal("ordinary open supervised parent with authorized supervisor should allow child decision piece")
	}
	if taskapp.FollowUpDecisionPieceAllowed(true, false, true, true, true, false, false, true) {
		t.Fatal("multi-issue investigation parent must keep its stricter findings decision piece rule")
	}
	if taskapp.FollowUpDecisionPieceAllowed(true, false, false, true, false, false, false, true) {
		t.Fatal("unauthorized cross-conversation reviewer must not open a child decision piece")
	}
	if taskapp.FollowUpDecisionPieceAllowed(true, true, false, true, true, false, false, true) {
		t.Fatal("closed parent must not mint an unsupervised child decision piece")
	}
	if taskapp.FollowUpDecisionPieceAllowed(true, false, false, true, true, false, true, true) {
		t.Fatal("already-supervised child uses its own ledger, not decision piece")
	}
}

func TestMovedReviewHelpers(t *testing.T) {
	if got := taskapp.NormalizeFollowUpMode("  DeCiDe "); got != taskapp.FollowUpModeDecide {
		t.Fatalf("NormalizeFollowUpMode = %q", got)
	}
	if !taskapp.FollowUpAllowsNoTodo(taskapp.FollowUpModeDone) || !taskapp.FollowUpAllowsNoTodo(taskapp.FollowUpModeDropped) {
		t.Fatal("done and dropped should allow no follow-up to-do")
	}
	if taskapp.FollowUpAllowsNoTodo(taskapp.FollowUpModeDecide) || taskapp.FollowUpAllowsNoTodo("") {
		t.Fatal("decide and empty mode should not allow omitting follow-up to-do")
	}
	checks := []assistantwire.ReviewCheck{{Criterion: "C1", Met: false, Evidence: "missing"}}
	if got := taskapp.ReviewSupersededReason("rework", "", "", "", checks); got != "C1: missing" {
		t.Fatalf("ReviewSupersededReason = %q", got)
	}
	if got := taskapp.ReviewReply("note", checks); !strings.Contains(got, "C1: missing") {
		t.Fatalf("ReviewReply = %q", got)
	}
	if got := taskapp.LinkedParentIDs("p1", []string{"p2"}); len(got) != 2 || got[0] != "p2" || got[1] != "p1" {
		t.Fatalf("LinkedParentIDs = %#v", got)
	}
	if !taskapp.IsActiveSupervisionState("working") || taskapp.IsActiveSupervisionState("needs_user") {
		t.Fatal("IsActiveSupervisionState mismatch")
	}
	if !taskapp.HasScheduleTime(nil, nil, "2026-12-20", nil) || taskapp.HasScheduleTime(nil, nil, "", nil) {
		t.Fatal("HasScheduleTime mismatch")
	}
}
