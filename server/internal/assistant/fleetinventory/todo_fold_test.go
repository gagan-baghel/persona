package fleetinventory_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/fleetinventory"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestFoldFleetCountsCrossMachineTodoLinkedChildOnce(t *testing.T) {
	origins := map[string]string{"todo-1": "conv"}
	parent := proto.Session{SessionID: "conv", State: proto.StateIdle}
	child := proto.Session{
		SessionID: "worker", State: proto.StateWorking, ParentSessionID: "conv",
		Todo:      &proto.TodoRef{ID: "todo-1"},
		Hierarchy: &proto.SessionHierarchy{ParentMachineID: "machine-a"},
	}
	machines := map[string][]fleetinventory.Entry{
		"machine-a": fleetinventory.EntriesWithTodos([]proto.Session{parent}, nil, origins),
		"machine-b": fleetinventory.EntriesWithTodos([]proto.Session{child}, nil, origins),
	}
	folds := fleetinventory.FoldFleetEntries(machines)
	fold := folds["machine-a"]
	if got := fold.TodoLinked()["conv"].Working; got != 1 {
		t.Fatalf("cross-machine todo-linked = %+v, want one working", fold.TodoLinked())
	}
	rows := []proto.Session{parent}
	fold.Apply(rows)
	if rows[0].Children().Working != 1 {
		t.Fatalf("folded children = %+v, want the cross-machine child", rows[0].Children())
	}
}

func TestFoldSessionsDoesNotDeductANonListedChild(t *testing.T) {
	origins := map[string]string{"todo-1": "conv"}
	parent := proto.Session{SessionID: "conv"}
	child := proto.Session{
		SessionID: "worker", State: proto.StateWorking, ParentSessionID: "conv", Archived: true,
		Todo: &proto.TodoRef{ID: "todo-1"},
	}
	fold := fleetinventory.FoldSessionsWithTodos([]proto.Session{parent, child}, nil, origins)
	if len(fold.TodoLinked()) != 0 {
		t.Fatalf("archived child produced a deduction: %+v", fold.TodoLinked())
	}
}
