package taskapp

import (
	"strings"
	"testing"
	"time"
)

func TestApplySupervisedWorkingAndStaleAcceptRefusal(t *testing.T) {
	now := time.Date(2026, 12, 14, 16, 30, 0, 123456789, time.UTC)
	wantAt := now.Truncate(time.Microsecond)

	t.Run("never judged or reviewed stays unmarked", func(t *testing.T) {
		state := ""
		var resumed *time.Time
		changed, clearWait, endedPending := ApplySupervisedWorking(&state, 0, 0, false, now, &resumed)
		if changed || clearWait || endedPending || state != "" || resumed != nil {
			t.Fatalf("got changed=%v clearWait=%v endedPending=%v state=%q resumed=%v", changed, clearWait, endedPending, state, resumed)
		}
		if err := StaleAcceptRefusal("todo_1", "accepted", true, true, resumed); err != nil {
			t.Fatalf("unexpected refusal: %v", err)
		}
	})

	t.Run("pending_review sets resumed_at and resets state", func(t *testing.T) {
		state := reviewPendingState
		var resumed *time.Time
		changed, clearWait, endedPending := ApplySupervisedWorking(&state, 0, 0, false, now, &resumed)
		if !changed || clearWait || !endedPending || state != "" || resumed == nil || !resumed.Equal(wantAt) {
			t.Fatalf("got changed=%v clearWait=%v endedPending=%v state=%q resumed=%v", changed, clearWait, endedPending, state, resumed)
		}
		if err := StaleAcceptRefusal("todo_1", "accepted", true, true, resumed); err == nil || !strings.Contains(err.Error(), "new round of work") {
			t.Fatalf("expected refusal, got %v", err)
		}
		if err := StaleAcceptRefusal("todo_1", "accepted", false, true, resumed); err == nil {
			t.Fatal("expected refusal when reopened before lock")
		}
		if err := StaleAcceptRefusal("todo_1", "accepted", false, false, resumed); err != nil {
			t.Fatalf("closed task should not be refused: %v", err)
		}
		for _, verdict := range []string{"rework", "needs_user", "parked", "cancelled"} {
			if err := StaleAcceptRefusal("todo_1", verdict, true, true, resumed); err != nil {
				t.Fatalf("verdict %q should not be refused: %v", verdict, err)
			}
		}
	})

	t.Run("rework keeps state and marks resumed_at", func(t *testing.T) {
		state := reviewReworkState
		var resumed *time.Time
		changed, clearWait, endedPending := ApplySupervisedWorking(&state, 1, 1, false, now, &resumed)
		if !changed || clearWait || endedPending || state != reviewReworkState || resumed == nil || !resumed.Equal(wantAt) {
			t.Fatalf("got changed=%v clearWait=%v endedPending=%v state=%q resumed=%v", changed, clearWait, endedPending, state, resumed)
		}
	})

	t.Run("empty state after prior review marks resumed_at", func(t *testing.T) {
		// Covers endParkOnDecision and ownerCannotAnswer clearing round-0 state to "".
		state := ""
		var resumed *time.Time
		changed, clearWait, endedPending := ApplySupervisedWorking(&state, 0, 1, false, now, &resumed)
		if !changed || clearWait || endedPending || state != "" || resumed == nil || !resumed.Equal(wantAt) {
			t.Fatalf("got changed=%v clearWait=%v endedPending=%v state=%q resumed=%v", changed, clearWait, endedPending, state, resumed)
		}
	})

	t.Run("needs_user without wait preserves state and marks resumed_at", func(t *testing.T) {
		state := reviewNeedsUserState
		var resumed *time.Time
		changed, clearWait, endedPending := ApplySupervisedWorking(&state, 0, 1, false, now, &resumed)
		if !changed || clearWait || endedPending || state != reviewNeedsUserState || resumed == nil || !resumed.Equal(wantAt) {
			t.Fatalf("got changed=%v clearWait=%v endedPending=%v state=%q resumed=%v", changed, clearWait, endedPending, state, resumed)
		}
	})

	t.Run("owner wait clears wait and marks resumed_at", func(t *testing.T) {
		state := ""
		var resumed *time.Time
		changed, clearWait, endedPending := ApplySupervisedWorking(&state, 0, 0, true, now, &resumed)
		if !changed || !clearWait || endedPending || state != "" || resumed == nil || !resumed.Equal(wantAt) {
			t.Fatalf("got changed=%v clearWait=%v endedPending=%v state=%q resumed=%v", changed, clearWait, endedPending, state, resumed)
		}
	})
}
