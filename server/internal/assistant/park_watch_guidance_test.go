//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"strings"
	"testing"
	"time"
)

func TestExternalEventParkWithoutWatchIsAcceptedWithAdvice(t *testing.T) {
	s, _, todo := newSupervisedService(t)
	answer, err := reviewErr(s, todo.ID, parkEvidenceArgs("external_event"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer, "add evidence.watch") {
		t.Fatalf("accepted receipt lacks watch advice: %s", answer)
	}
	current := todoNow(s, todo.ID)
	if current.Supervision.State != reviewParked || current.DoneAt != nil || current.Supervision.parking() == nil {
		t.Fatalf("advice must leave the accepted park open: %+v", current)
	}
}

func TestParkWatchAdviceOnlyForUnwatchedExternalWait(t *testing.T) {
	for _, tc := range []struct {
		name, waitingOn string
		evidence        *ParkEvidence
		want            bool
	}{
		{"external event", parkExternalEvent, &ParkEvidence{Kind: "external_event"}, true},
		{"legacy external event", parkExternalEvent, nil, true},
		{"command watch", parkExternalEvent, &ParkEvidence{Kind: "watch", Watch: &parkWatch{}}, false},
		{"person reply", parkSomeoneElse, &ParkEvidence{Kind: "person_reply"}, false},
		{"date", parkDate, &ParkEvidence{Kind: "date"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, modelLed := range []bool{false, true} {
				answer := parkedAnswerForPolicy("todo_test", Parked{WaitingOn: tc.waitingOn, Evidence: tc.evidence, Until: time.Now().Add(time.Hour), Count: 1}, time.UTC, modelLed)
				if got := strings.Contains(answer, "add evidence.watch"); got != tc.want {
					t.Fatalf("modelLed=%v advice=%v, want %v: %s", modelLed, got, tc.want, answer)
				}
			}
		})
	}
}
