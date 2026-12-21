package bgjobwire_test

import (
	"encoding/json"
	"testing"

	w "github.com/nwverse/persona/server/internal/bgjobwire"
)

func TestSupervisedJobsWakeRoundTrip(t *testing.T) {
	want := w.Wake{JobID: "one", Supervisor: "lead", IncidentSeq: 3, Reminder: 2, AlertState: "paused", ReasonCode: "stop_file"}
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got w.Wake
	if err = json.Unmarshal(b, &got); err != nil || got != want {
		t.Fatal(got, err)
	}
}
