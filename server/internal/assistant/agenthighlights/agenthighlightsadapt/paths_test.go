package agenthighlightsadapt_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/agenthighlights/agenthighlightsadapt"
	"github.com/nwverse/persona/server/internal/assistant/fleetcount/fleetcountadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/clock/clocktest"
	"github.com/nwverse/persona/server/internal/proto"
)

var pathsNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

// lanes renders a projection as "kind: id score, …" per group.
func lanes(p assistantwire.AgentsHighlights) string {
	var out []string
	for _, g := range p.Groups {
		var items []string
		for _, it := range g.Items {
			items = append(items, fmt.Sprintf("%s %.1f", it.SessionID, it.Score))
		}
		out = append(out, string(g.Kind)+": "+strings.Join(items, ", "))
	}
	return strings.Join(out, " | ")
}

// A card waits on the owner, a stopped session blocks nothing: a card comes first in Needs you and a fresh turn error
// after it, below it in score, whether or not the session's view is attached; an error older than a day is not there.
func TestNeedsYouListsCardsBeforeFreshErrorsOnBothPaths(t *testing.T) {
	sessions := func() []proto.Session {
		return []proto.Session{
			{MachineID: "m1", SessionID: "s-card", Title: "Pick a theme", Status: proto.StatusBlocked, State: proto.StateNeedsYou,
				PendingInteractions: 1, UpdatedAt: pathsNow.Add(-time.Minute)},
			{MachineID: "m1", SessionID: "s-error", Title: "Release notes", Status: proto.StatusIdle, State: proto.StateIdle,
				TurnError: "API Error: overloaded", UpdatedAt: pathsNow.Add(-time.Hour)},
			{MachineID: "m1", SessionID: "s-error-old", Title: "Old notes", Status: proto.StatusIdle, State: proto.StateIdle,
				TurnError: "API Error: overloaded", UpdatedAt: pathsNow.Add(-72 * time.Hour)},
		}
	}
	records := func(list []proto.Session) []agenthighlightsadapt.Record {
		out := make([]agenthighlightsadapt.Record, len(list))
		for i := range list {
			out[i] = agenthighlightsadapt.Record{Session: list[i]}
		}
		return out
	}
	// Without a view the adapter reads the row itself: a card is view rank 0, a turn error rank 1.
	bare := lanes(agenthighlightsadapt.Project(records(sessions()), clocktest.Fixed(pathsNow).Now()))
	if want := "needs_you: s-card 1000.0, s-error 949.0"; bare != want {
		t.Fatalf("without views:\n got: %s\nwant: %s", bare, want)
	}
	// With the manager's views an error is rank 0 and a counted card rank 10; the order stays the same.
	viewed := sessions()
	var views fleetcountadapt.Views
	views.Attach(viewed, func(*proto.Session) bool { return false },
		[]proto.Interaction{{ID: "card-1", MachineID: "m1", SessionID: "s-card", Kind: "question", CreatedAt: pathsNow.Add(-time.Minute)}})
	if v := viewed[1].View(); v == nil || v.Phase != "error" {
		t.Fatalf("the turn error's view: %+v", v)
	}
	got := lanes(agenthighlightsadapt.Project(records(viewed), clocktest.Fixed(pathsNow).Now()))
	if want := "needs_you: s-card 990.0, s-error 950.0"; got != want {
		t.Fatalf("with views:\n got: %s\nwant: %s", got, want)
	}
}

// A quiet task's session (Session.Quiet) is Persona's work even when the hub names no supervised to-do for it: the
// owner writing to it does not keep it in Focused as it keeps their own.
func TestQuietTaskSessionIsPersonasWork(t *testing.T) {
	wrote := pathsNow.Add(-60 * time.Hour)
	rec := func(id string, quiet bool) agenthighlightsadapt.Record {
		return agenthighlightsadapt.Record{
			Session: proto.Session{MachineID: "m1", SessionID: id, Title: id, Status: proto.StatusIdle, State: proto.StateIdle,
				Quiet: quiet, UpdatedAt: wrote.Add(-time.Hour)},
			LastOpenedAt: wrote, LastUserMsgAt: wrote,
		}
	}
	got := lanes(agenthighlightsadapt.Project([]agenthighlightsadapt.Record{rec("s-own", false), rec("s-quiet-task", true)},
		clocktest.Fixed(pathsNow).Now()))
	if want := "focused: s-own 3.7 | recent_quiet: s-quiet-task 1.1"; got != want {
		t.Fatalf("quiet task:\n got: %s\nwant: %s", got, want)
	}
}
