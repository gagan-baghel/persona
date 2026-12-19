package readiness

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestReadinessRecoveryRepeatedReadsDoNotRewriteEvidence(t *testing.T) {
	at := time.Now().Add(-time.Minute)
	_, s, st := readyMachineRD1(t, proto.Session{SessionID: "m1", Assistant: true, Launcher: "claude",
		Status: proto.StatusDone, State: proto.StateIdle, LastText: "Recovered answer", UpdatedAt: at})
	seedReadinessFailureRD1(t, s, at.Add(-time.Minute))
	getReadinessRD1(t, s, "", "en")
	before := st.Puts()
	getReadinessRD1(t, s, "", "en")
	getReadinessRD1(t, s, "", "en")
	after := st.Puts()
	if before != after {
		t.Fatalf("unchanged readiness rewrote evidence: %d -> %d", before, after)
	}
	if got := s.RecordNow(context.Background()).Success.At; !got.Equal(at) {
		t.Fatalf("evidence timestamp changed: got %s, want %s", got, at)
	}
}

func TestReadinessRecoveryFailureWinsTimestampTie(t *testing.T) {
	at := time.Now().Add(-time.Minute)
	main := proto.Session{SessionID: "m1", Assistant: true, Launcher: "claude",
		Status: proto.StatusDone, State: proto.StateIdle, LastText: "Recovered answer", UpdatedAt: at}
	f, s, st := readyMachineRD1(t, main)
	getReadinessRD1(t, s, "", "en")
	seedReadinessFailureRD1(t, s, at)
	main.Status, main.State = proto.StatusOffline, proto.StateOffline
	f.setSessions("server", main)
	r := getReadinessRD1(t, newServiceOnRD1(t, f, st), "", "en")
	if r.Ready || readinessStepRD1(t, r, StepModel).Code != proto.TurnErrorAuthFailed {
		t.Fatalf("saved success hid a same-time failure: %+v", r)
	}
}
