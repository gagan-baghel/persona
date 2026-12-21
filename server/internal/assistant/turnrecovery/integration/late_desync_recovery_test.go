package integration_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

const desyncErrText = "agent executor error: expected pending tool step at index 13714, got status CORTEX_STEP_STATUS_CANCELED (not run: run_command)"

func TestAssistantViewedRuntimeStepDesyncBackfillContinuesOnce(t *testing.T) {
	t.Parallel()
	hub := newRecoveryHub(nil)
	st := newRecoveryStore()
	seedConfig(t, st, "", true, nil)

	main := proto.Session{
		MachineID:     "box",
		SessionID:     "main",
		Title:         "main",
		Assistant:     true,
		Status:        proto.StatusIdle,
		State:         proto.StateIdle, // actively viewed conversation (not StateUnread)
		Launcher:      "agy",
		Agent:         "agy",
		Model:         "gemini-pro",
		TurnError:     desyncErrText,
		TurnErrorKind: proto.TurnErrorTransient,
		TurnErrorCode: proto.TurnErrorRuntimeStepDesync,
		UpdatedAt:     time.Now().UTC().Add(-time.Minute).Truncate(time.Second),
	}
	e := triggerAndWaitTriage(t, hub, st, main)
	if e.WakeAt == nil || e.Work.On != proto.WaitTransient {
		t.Fatalf("viewed assistant desync was not scheduled by backfill: %+v", e)
	}
	_, sends := wakeAndWait(t, hub, st, "main", true)
	if len(sends) != 1 || !strings.Contains(fmt.Sprint(sends[0]["text"]), "run_command") {
		t.Fatalf("viewed assistant desync continuation = %+v, want continuation naming run_command", sends)
	}

	// Subsequent service pass on the same already-triaged turn must not re-triage or resend.
	svc := newService(t, hub, st)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	svc.Run(ctx)
	if extra := hub.takeSends(); len(extra) != 0 {
		t.Fatalf("subsequent backfill sent %+v, want no extra continue", extra)
	}
}

func TestLateRuntimeStepDesyncViaSessionsChangedAndPrematureDone(t *testing.T) {
	t.Parallel()
	t.Run("stopped sign-in turn updated via SessionsChanged recovers once", func(t *testing.T) {
		hub := newRecoveryHub(nil)
		st := newRecoveryStore()
		seedConfig(t, st, "", true, nil)
		svc := newService(t, hub, st)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		stoppedCh := make(chan struct{})
		go func() {
			defer close(stoppedCh)
			svc.Run(ctx)
		}()
		t.Cleanup(func() {
			cancel()
			<-stoppedCh
		})

		turnAt := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
		first := proto.Session{
			MachineID:     "box",
			SessionID:     "main",
			Title:         "main",
			Assistant:     true,
			Status:        proto.StatusIdle,
			State:         proto.StateIdle,
			Launcher:      "agy",
			Agent:         "agy",
			TurnError:     "the Antigravity CLI signed in again",
			TurnErrorKind: proto.TurnErrorStopped,
			UpdatedAt:     turnAt,
		}
		hub.setSessions("box", first)
		svc.SessionsChanged(ctx, assistant.DeviceSessions{MachineID: "box", Sessions: []proto.Session{first}})

		late := first
		late.TurnError = desyncErrText
		late.TurnErrorKind = proto.TurnErrorTransient
		late.TurnErrorCode = proto.TurnErrorRuntimeStepDesync
		hub.setSessions("box", late)
		st.drainPuts()
		svc.SessionsChanged(ctx, assistant.DeviceSessions{MachineID: "box", Sessions: []proto.Session{late}})

		deadline := time.NewTimer(15 * time.Second)
		defer deadline.Stop()
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			if e, ok := st.entry("box", "main"); ok && e.WakeAt != nil && e.Work.On == proto.WaitTransient {
				break
			}
			select {
			case <-st.putCh:
			case <-ticker.C:
			case <-deadline.C:
				e, ok := st.entry("box", "main")
				t.Fatalf("timed out waiting for late SessionsChanged desync triage (ok=%v, work=%+v)", ok, e)
			}
		}
	})

	t.Run("premature WorkDone triage on same turn re-triages once runtime_step_desync arrives", func(t *testing.T) {
		hub := newRecoveryHub(nil)
		st := newRecoveryStore()
		seedConfig(t, st, "", true, nil)

		turnAt := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
		_ = st.PutSessionWork(context.Background(), db.SessionWork{
			MachineID: "box",
			SessionID: "worker",
			TurnAt:    turnAt,
			Work:      proto.WorkState{Phase: proto.WorkDone, By: "model", TurnAt: turnAt, Line: "Done"},
		})

		late := proto.Session{
			MachineID:     "box",
			SessionID:     "worker",
			Title:         "worker",
			Status:        proto.StatusDone,
			State:         proto.StateIdle,
			Launcher:      "agy",
			Agent:         "agy",
			TurnError:     desyncErrText,
			TurnErrorKind: proto.TurnErrorTransient,
			TurnErrorCode: proto.TurnErrorRuntimeStepDesync,
			UpdatedAt:     turnAt,
			Work:          &proto.WorkState{Phase: proto.WorkDone, By: "model", TurnAt: turnAt, Line: "Done"},
		}
		hub.setSessions("box", late)
		st.drainPuts()
		runUntil(t, hub, st, func() bool {
			e, ok := st.entry("box", "worker")
			return ok && e.WakeAt != nil && e.Work.On == proto.WaitTransient
		})
		_, sends := wakeAndWait(t, hub, st, "worker", true)
		if len(sends) != 1 || !strings.Contains(fmt.Sprint(sends[0]["text"]), "run_command") {
			t.Fatalf("premature WorkDone continuation = %+v, want continuation naming run_command", sends)
		}
	})
}
