package autopull

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestPendingSnapshotOwnerWaitScope(t *testing.T) {
	t.Run("todo_scoped_wait_holds_worker_and_todo_only", func(t *testing.T) {
		snap := NewPendingSnapshot()
		snap.AddOwnerWait("worker1", "lead1", "t_card")
		if snap.HasSession("lead1") {
			t.Fatal("supervisor session must not be held by a to-do-scoped expired owner wait")
		}
		if !snap.HasSession("worker1") || !snap.HasTodo("t_card") || !snap.HasTodoCard("t_card", "") {
			t.Fatal("worker session and to-do must remain held by the expired owner wait")
		}
		if snap.HasTodo("t_other") || snap.HasTodoCard("t_other", "") {
			t.Fatal("unrelated to-do must not be held")
		}
	})

	t.Run("supervisor_own_wait_without_todo_holds_supervisor", func(t *testing.T) {
		snap := NewPendingSnapshot()
		snap.AddOwnerWait("lead1", "lead1", "")
		if !snap.HasSession("lead1") {
			t.Fatal("leader's own wait (no to-do) must hold the leader session")
		}
		snap2 := NewPendingSnapshot()
		snap2.AddOwnerWait("", "lead1", "")
		if !snap2.HasSession("lead1") {
			t.Fatal("supervisor-only wait with no to-do must hold the supervisor session")
		}
	})

	t.Run("interaction_matches_session_todo_and_plan_input", func(t *testing.T) {
		snap := NewPendingSnapshot()
		snap.AddInteraction(proto.Interaction{
			ID:        "ix1",
			SessionID: "worker2",
			ToolInput: json.RawMessage(`{"plan_id":"plan_42"}`),
		})
		if !snap.HasSession("worker2") || !snap.HasTodoCard("t_any", "plan_42") || snap.HasTodoCard("t_any", "plan_other") {
			t.Fatal("interaction card matching failed")
		}
	})
}
