package runtimeextras

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// A session.turn names the message a turn runs as its send carried it, the process's id and the turn's number, and
// whether the open turn took it in. Which turn it is follows the order the process prints its lines in, whenever the
// message was written: the first message started after a result opens the next turn and every one started before the
// next result joins it, so an owner's message written in the gap after a result, which Claude Code takes into the turn
// the queued third-party message opens, joins that turn instead of opening one (which would end the third-party
// turn's mark). A turn the process starts on its own (Began) is joined the same way. The end of a turn the reader did
// not see open numbers none; a held message going in, and one a runtime answered queued, are reported without a turn.
func TestTurnReports(t *testing.T) {
	relay := InputOf(WithOnceID(context.Background(), "relay-1"), "")
	owner := InputOf(context.Background(), "app-1")
	var turns TurnState
	var got []string
	report := func(r TurnReport) {
		b, _ := json.Marshal(r)
		got = append(got, string(b))
	}
	report(turns.Ended("c1"))          // a result of a turn that began before the reader: numbered none
	report(turns.Started("c1", owner)) // the first turn opens with the owner's message
	report(turns.Ended("c1"))          // its result
	report(turns.Started("c1", relay)) // the queued relay opens the next turn
	report(turns.Started("c1", owner)) // the owner's message written in the gap after the result: taken in
	report(turns.Ended("c1"))
	turns.Began()                            // a background task's report starts a turn
	report(turns.Started("c1", TurnInput{})) // taken into it
	report(turns.Ended("c1"))
	report(HeldInput("c1", InputNamed("held-1", "")))
	report(QueuedInput("c1", InputNamed("", "wake-1")))
	want := []string{
		`{"session_id":"c1","ended":true}`,
		`{"session_id":"c1","client_msg_id":"app-1","process":"P","turn":1}`,
		`{"session_id":"c1","process":"P","turn":1,"ended":true}`,
		`{"session_id":"c1","once_id":"relay-1","process":"P","turn":2}`,
		`{"session_id":"c1","client_msg_id":"app-1","process":"P","turn":2,"joined":true}`,
		`{"session_id":"c1","process":"P","turn":2,"ended":true}`,
		`{"session_id":"c1","process":"P","turn":3,"joined":true}`,
		`{"session_id":"c1","process":"P","turn":3,"ended":true}`,
		`{"session_id":"c1","client_msg_id":"held-1","held":true}`,
		`{"session_id":"c1","once_id":"wake-1","queued":true}`,
	}
	if strings.ReplaceAll(strings.Join(got, "\n"), turns.process, "P") != strings.Join(want, "\n") {
		t.Fatalf("reported\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	var other TurnState
	if other.Started("c1", relay); other.process == turns.process || len(turns.process) != 16 {
		t.Fatalf("two processes numbered their turns under %q and %q", turns.process, other.process)
	}
	TurnReport{}.Send(nil) // no manager to tell: nothing happens
}
