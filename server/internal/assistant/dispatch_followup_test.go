//go:build !assistant_shard || assistant_task

package assistant

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A nonempty per-candidate declaration survives into the plan; missing or empty coverage names the exact to-do.
func TestFollowupDispatchSeparationCoverage(t *testing.T) {
	s, f, _ := briefService(t, "Continue the original work")
	todo, err := s.createTodo(t.Context(), "Fix the landscape crash on login", "", "conv1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.linkTodoAgent(t.Context(), todo.ID, "box", "original01", "login", "/code/app", "claude"); err != nil {
		t.Fatal(err)
	}
	f.setSessions("box", proto.Session{SessionID: "original01", MachineID: "box", Status: proto.StatusIdle, State: proto.StateIdle, Agent: "claude"})
	args := func(distinct []TaskDistinctFrom) map[string]any {
		return briefTask(map[string]any{"title": "Fix the landscape crash on login", "prompt": "Reproduce the landscape login crash",
			"owner_step": "outward", "distinct_from": distinct})
	}
	for _, tc := range []struct {
		name     string
		distinct []TaskDistinctFrom
	}{
		{"missing", nil},
		{"empty", []TaskDistinctFrom{{TodoID: todo.ID, Reason: " \n "}}},
		{"wrong candidate", []TaskDistinctFrom{{TodoID: "todo_other", Reason: "Independent validation"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, refused := tool(t, s, "task_plan", args(tc.distinct))
			if !refused || !strings.Contains(got, todo.ID) || !strings.Contains(got, "nonempty reason") {
				t.Fatalf("uncovered dispatch was not named: refused=%v %s", refused, got)
			}
		})
	}
	reason := "Independent validation on a clean checkout"
	got, refused := tool(t, s, "task_plan", args([]TaskDistinctFrom{{TodoID: todo.ID, Reason: "  " + reason + "  "}}))
	planID := planIDRe.FindString(got)
	if refused || planID == "" {
		t.Fatalf("covered separate work was refused: %v %s", refused, got)
	}
	plan, err := s.loadPlan(t.Context(), planID)
	if err != nil || len(plan.Tasks) != 1 || len(plan.Tasks[0].DistinctFrom) != 1 ||
		plan.Tasks[0].DistinctFrom[0].Reason != reason {
		t.Fatalf("trimmed separation reason was not kept on the plan: %+v %v", plan, err)
	}
}

func TestUserCheckScopeExpansionRestartsOriginalTask(t *testing.T) {
	s, _, todo := acceptedForUserCheck(t)
	old := askOf(s, todo.ID)
	if old == nil {
		t.Fatal("no personal verification")
	}
	criteria := append([]string{}, todo.Supervision.DoneWhen...)
	criteria = append(criteria, "The chart also includes the new comparison")
	got, refused := tool(t, s, "task_scope", map[string]any{"todo_id": todo.ID, "change": "Include the new comparison", "why": "The owner added a requirement", "done_when": criteria})
	if refused {
		t.Fatal(got)
	}
	cur := todoNow(s, todo.ID)
	if cur.DoneAt != nil || cur.Supervision.state(cur) == reviewUserCheck || cur.ReopenedAt == nil || len(cur.Supervision.DoneWhen) != len(criteria) {
		t.Fatalf("scope did not restart work: %+v", cur)
	}
	if len(cur.Agents) != len(todo.Agents) || cur.Agents[0].SessionID != todo.Agents[0].SessionID {
		t.Fatal("original Agent changed")
	}
	if result, err := s.acceptTry(t.Context(), todo.ID, old.MessageID); err != nil || result.taken {
		t.Fatalf("old Pass remains usable: %+v %v", result, err)
	}
}
