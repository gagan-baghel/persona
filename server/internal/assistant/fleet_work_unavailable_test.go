//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestUnavailableHistoryDoesNotCreateTaskFollowUp(t *testing.T) {
	now := time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC)
	ended := now.Add(-8 * time.Hour)
	reported := proto.WorkState{Phase: proto.WorkDone, TurnAt: ended}
	facts := projection.Facts{
		ID: "task", Title: "Sample task", Origin: "direction",
		CreatedAt: now.Add(-24 * time.Hour), UpdatedAt: now.Add(-12 * time.Hour),
		Supervision: &projection.Supervision{Supervisor: "direction"},
		Agents:      []projection.Agent{{MachineID: "mac", SessionID: "first"}, {MachineID: "mac", SessionID: "second"}},
	}
	first := proto.Session{MachineID: "mac", SessionID: "first", Status: proto.StatusIdle,
		State: proto.StateIdle, UpdatedAt: now.Add(-4 * time.Hour)}
	// The same stopped worker alternates between readable history and a bounded scan's
	// unavailable placeholder. Neither is new work or a new request to the owner.
	for index, status := range []string{proto.StatusOffline, proto.StatusUnknown, proto.StatusOffline, proto.StatusUnknown} {
		row := proto.Session{MachineID: "mac", SessionID: "second", SourceKind: "codex_history",
			Status: status, State: status, UpdatedAt: ended, Capabilities: &proto.SessionCapabilities{}}
		row.Work = workOf(i18n.En, row, &reported, nil)
		row.State = workState(row.State, row.Work)
		facts.Sessions = []proto.Session{first, row}
		views, waits := projection.ViewsAndWaits([]projection.Facts{facts}, now.Add(time.Duration(index)*time.Second))
		if views[0].Section != assistantwire.TodoListSectionTodo || views[0].Reason != assistantwire.TodoReasonRest || waits[0] != nil {
			t.Fatalf("transition %d (%s) manufactured a follow-up: view=%+v wait=%+v work=%+v", index, status, views[0], waits[0], row.Work)
		}
	}
	// A readable stopped turn still supplies real evidence for an unfinished task.
	row := proto.Session{MachineID: "mac", SessionID: "second", Status: proto.StatusIdle,
		State: proto.StateIdle, UpdatedAt: ended, Capabilities: &proto.SessionCapabilities{Read: true}}
	row.Work = workOf(i18n.En, row, &reported, nil)
	facts.Sessions = []proto.Session{first, row}
	if view := projection.View(facts, now); view.Reason != assistantwire.TodoReasonStoppedUnfinished {
		t.Fatalf("readable unfinished work lost its follow-up: %+v", view)
	}
}

func TestUnavailableHistoryKeepsCurrentQuestion(t *testing.T) {
	row := proto.Session{SessionID: "worker", Status: proto.StatusUnknown, Capabilities: &proto.SessionCapabilities{}}
	question := proto.Interaction{ID: "question", Kind: proto.IxQuestion,
		Questions: []proto.Question{{Question: "Continue with the plan?"}}}
	got := workOf(i18n.En, row, nil, map[string]proto.Interaction{"worker": question})
	if got == nil || got.Phase != proto.WorkBlocked || got.On != proto.WaitUser {
		t.Fatalf("a current question must remain visible: %+v", got)
	}
}
