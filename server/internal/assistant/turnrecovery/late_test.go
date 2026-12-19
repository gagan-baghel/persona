package turnrecovery

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestLateTurnRecoveryEdge(t *testing.T) {
	desync := proto.Session{
		Status:        proto.StatusDone,
		TurnError:     "agent executor error: expected pending tool step at index 13714, got status CORTEX_STEP_STATUS_CANCELED (not run: run_command)",
		TurnErrorKind: proto.TurnErrorTransient,
		TurnErrorCode: proto.TurnErrorRuntimeStepDesync,
	}
	stopped := proto.Session{
		Status:        proto.StatusIdle,
		TurnError:     "the Antigravity CLI signed in again",
		TurnErrorKind: proto.TurnErrorStopped,
	}

	if trig, late := LateTurnRecovery(proto.StatusIdle, false, stopped); trig || late {
		t.Fatalf("stopped non-transient = (%v, %v), want (false, false)", trig, late)
	}
	if trig, late := LateTurnRecovery(proto.StatusIdle, false, desync); !trig || !late {
		t.Fatalf("late desync after idle = (%v, %v), want (true, true)", trig, late)
	}
	if trig, late := LateTurnRecovery(proto.StatusDone, true, desync); trig || !late {
		t.Fatalf("repeated poll after late recovery = (%v, %v), want (false, true)", trig, late)
	}
}

func TestPrematureDoneForLateTransientAndBackfillIdle(t *testing.T) {
	turnAt := time.Now().UTC().Truncate(time.Second)
	c := proto.Session{
		SessionID:     "main",
		Status:        proto.StatusIdle,
		State:         proto.StateIdle,
		UpdatedAt:     turnAt,
		TurnError:     "agent executor error: expected pending tool step at index 13714, got status CORTEX_STEP_STATUS_CANCELED",
		TurnErrorKind: proto.TurnErrorTransient,
		TurnErrorCode: proto.TurnErrorRuntimeStepDesync,
	}
	doneWork := &proto.WorkState{Phase: proto.WorkDone, TurnAt: turnAt}
	if !PrematureDoneForLateTransient(c, doneWork, true) {
		t.Fatal("expected unretired same-turn WorkDone to re-triage on late transient error")
	}
	retiredWork := &proto.WorkState{Phase: proto.WorkDone, TurnAt: turnAt, RetiredAt: turnAt}
	if PrematureDoneForLateTransient(c, retiredWork, true) {
		t.Fatal("retired turn must not re-triage")
	}

	// Non-assistant 503 on StateIdle is NOT eligible for idle backfill (preserves TestBackfillTriagesUnread),
	// whereas runtime_step_desync on StateIdle IS eligible, as is any mechanical Assistant session.
	idle503 := proto.Session{State: proto.StateIdle, TurnError: "API Error: 503 upstream", TurnErrorKind: proto.TurnErrorTransient}
	if CanBackfillIdle(idle503, true) {
		t.Fatal("non-assistant 503 on StateIdle must stay out of idle backfill")
	}
	if !CanBackfillIdle(c, true) {
		t.Fatal("runtime_step_desync on StateIdle must be eligible for backfill")
	}
	asst503 := idle503
	asst503.Assistant = true
	if !CanBackfillIdle(asst503, true) {
		t.Fatal("assistant session on StateIdle must be eligible for mechanical backfill")
	}
}
