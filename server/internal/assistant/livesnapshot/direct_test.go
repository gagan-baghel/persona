package livesnapshot

import (
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
)

// Direct keeps a failed start that Scope drops from the index for its detail row, and only what scope owns.
func TestDirectKeepsFailedStartsScopeIndexesAway(t *testing.T) {
	mine := prompts.SnapshotOwner{Supervisor: "lead"}
	snap := prompts.Snapshot{
		Tasks: []prompts.SnapshotTask{{ID: "t1", Owner: mine}},
		OpenTodos: []prompts.SnapshotOpenTodo{
			{ID: "t1", Owner: mine, Failed: true},
			{ID: "t2", Owner: mine},
			{ID: "t3", Owner: prompts.SnapshotOwner{Supervisor: "other"}, Failed: true},
			{ID: "t4", Failed: true}, // a personal to-do
		},
	}
	if scoped := Scope(snap, "lead"); len(scoped.OpenTodos) != 1 || scoped.OpenTodos[0].ID != "t2" {
		t.Fatalf("Scope index = %+v: the premise changed", scoped.OpenTodos)
	}
	if got := Direct(snap, "lead", true).OpenTodos; len(got) != 1 || got[0].ID != "t1" {
		t.Fatalf("Direct(lead) index = %+v, want t1", got)
	}
	if got := Direct(snap, "", true).OpenTodos; len(got) != 3 {
		t.Fatalf("Direct(\"\") index = %+v, want every failed start", got)
	}
	if got := Direct(snap, "lead", false); len(got.OpenTodos) != 4 || got.Scoped {
		t.Fatalf("unscoped Direct changed the snapshot: %+v", got)
	}
}
