package projection

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"testing"
	"time"
)

func TestUnhandledParkReminderNeedsYou(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	f := Facts{ID: "todo_test", Supervision: &Supervision{State: reviewParked, Parked: &Parked{Reason: "Read the observation window", Until: at.Add(-4 * time.Hour), WaitingOn: parkDate, FollowUpAt: at}}}
	before := Views([]Facts{f}, at.Add(-time.Nanosecond))[0]
	if before.Section != assistantwire.TodoListSectionWaiting {
		t.Fatalf("early escalation: %+v", before)
	}
	due := Views([]Facts{f}, at)[0]
	if due.Section != assistantwire.TodoListSectionNeedsYou || len(due.Asks) != 0 {
		t.Fatalf("missing follow-up or invented question: %+v", due)
	}
	f.Supervision.State = "rework"
	handled := Views([]Facts{f}, at)[0]
	if handled.Section == assistantwire.TodoListSectionNeedsYou {
		t.Fatalf("handled park still needs you: %+v", handled)
	}
}
