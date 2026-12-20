package runtimeextras

import (
	"context"
	"encoding/json"
	"testing"
)

// A session.turn names the message a turn runs as its send carried it, and whether the running turn took it in: one
// written into a turn that still runs joined it; one written while the process was idle, or started once the turn it
// was written into ended, opens a turn. An input with no ids is reported all the same, and so is a turn's end.
func TestTurnReports(t *testing.T) {
	relay := InputOf(WithOnceID(context.Background(), "relay-1"), "")
	owner := InputOf(context.Background(), "app-1")
	for _, c := range []struct {
		report TurnReport
		want   string
	}{
		{relay.Started("c1", true), `{"session_id":"c1","once_id":"relay-1","joined":true}`},
		{relay.Started("c1", false), `{"session_id":"c1","once_id":"relay-1"}`},
		{relay.Written(true).Started("c1", true), `{"session_id":"c1","once_id":"relay-1"}`},
		{owner.Written(false).Started("c1", true), `{"session_id":"c1","client_msg_id":"app-1","joined":true}`},
		{TurnInput{}.Started("c1", false), `{"session_id":"c1"}`},
		{TurnEnded("c1"), `{"session_id":"c1","ended":true}`},
	} {
		if got, _ := json.Marshal(c.report); string(got) != c.want {
			t.Errorf("reported %s, want %s", got, c.want)
		}
	}
	TurnEnded("c1").Send(nil) // no manager to tell: nothing happens
}
