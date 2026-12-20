package fleetstate

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestFinishedDueRule(t *testing.T) {
	at := func(id string, end time.Time, just bool) proto.Session {
		return proto.Session{SessionID: id, UpdatedAt: end.Add(time.Second), Work: &proto.WorkState{Phase: proto.WorkDone, TurnAt: end, JustFinished: just}}
	}
	early, late := time.Now().Add(-time.Hour), time.Now()
	if due := FinishedDue([]proto.Session{at("a", late, true), at("b", early, false), {SessionID: "c"}}, time.Hour); !due.Equal(late.Add(time.Hour)) {
		t.Fatalf("due %v: the Just finished row's end and the window", due)
	}
	if due := FinishedDue([]proto.Session{at("a", late, true), at("b", early, true)}, time.Hour); !due.Equal(early.Add(time.Hour)) {
		t.Fatalf("due %v: the first to run out", due)
	}
	if due := FinishedDue([]proto.Session{at("b", early, false)}, time.Hour); !due.IsZero() {
		t.Fatalf("due %v with none", due)
	}
}
