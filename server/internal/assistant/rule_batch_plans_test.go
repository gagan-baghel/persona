//go:build !assistant_shard || assistant_tools_prompts

package assistant

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// The rule count's plan pre-warm (#15683): the plans its decisions' to-dos name are read in one TaskPlansByID call
// before ruleDecisionRuns, a missing plan is an explicit nil (no per-to-do reload), and a failed read degrades to the
// empty map without failing the count. In memory and deterministic; no external database.

func TestRulePlansForDecisionsReadsInOneBatch(t *testing.T) {
	st := newCountingBatchPlanStore()
	s := batchPlansService(t, st)
	// The fixture's pieces already name 300 distinct plans. Add two decision rows sharing one plan, one row naming a
	// missing plan, one row for an unknown to-do and one for a to-do without a plan.
	missingID := "todo_piece000001"
	st.planMemStore.pmu.Lock()
	delete(st.planMemStore.plans, "plan_gate000001")
	st.planMemStore.pmu.Unlock()

	decisions := []db.TodoDecisionRow{
		{TodoID: "todo_piece000000", CreatedAt: time.Date(2026, 10, 2, 9, 0, 0, 0, time.UTC)},
		{TodoID: "todo_piece000002", CreatedAt: time.Date(2026, 10, 2, 9, 1, 0, 0, time.UTC)},
		{TodoID: "todo_piece000000", CreatedAt: time.Date(2026, 10, 2, 9, 2, 0, 0, time.UTC)}, // same plan again: no second read
		{TodoID: missingID, CreatedAt: time.Date(2026, 10, 2, 9, 3, 0, 0, time.UTC)},
		{TodoID: "todo_missing_decision_todo", CreatedAt: time.Date(2026, 10, 2, 9, 4, 0, 0, time.UTC)},
		{TodoID: "todo_root000000", CreatedAt: time.Date(2026, 10, 2, 9, 5, 0, 0, time.UTC)}, // no PlanID
	}
	st.reset()
	seen := s.rulePlansForDecisions(withBatchPlanCount(context.Background()), decisions)
	if one, batch, ids := st.snapshot(); one != 0 || batch != 1 || ids != 3 {
		t.Fatalf("the pre-warm made %d TaskPlan and %d batch calls (%d ids), want 0, 1, 3", one, batch, ids)
	}
	if seen["plan_gate000000"] == nil || seen["plan_gate000002"] == nil {
		t.Fatalf("the pre-warm lost present plans: %d entries", len(seen))
	}
	if p, ok := seen["plan_gate000001"]; !ok || p != nil {
		t.Fatalf("the missing plan = %v (present %t), want an explicit nil", p, ok)
	}

	// ruleTodoScope over the pre-warmed map never falls back to a single read, including the missing plan.
	st.reset()
	for _, todoID := range []string{"todo_piece000000", "todo_piece000002", missingID} {
		todo, ok := s.todoNow(todoID)
		if !ok {
			t.Fatalf("to-do %s disappeared", todoID)
		}
		s.ruleTodoScope(withBatchPlanCount(context.Background()), todo, seen)
	}
	if one, batch, _ := st.snapshot(); one != 0 || batch != 0 {
		t.Fatalf("the scope lookups made %d TaskPlan and %d batch calls, want none", one, batch)
	}

	// A failed batch read degrades to the empty map; the rule count is never failed by it.
	st.fail.Store(true)
	st.reset()
	if got := s.rulePlansForDecisions(withBatchPlanCount(context.Background()), decisions); len(got) != 0 {
		t.Fatalf("a failed pre-warm answered %d entries, want none", len(got))
	}
	if one, batch, _ := st.snapshot(); one != 0 || batch != 1 {
		t.Fatalf("the failed pre-warm made %d TaskPlan and %d batch calls, want 0 and 1", one, batch)
	}
}

func TestRulePlansForDecisionsStoreless(t *testing.T) {
	s := batchPlansService(t, nil)
	decisions := []db.TodoDecisionRow{
		{TodoID: "todo_piece000000", CreatedAt: time.Date(2026, 10, 2, 9, 0, 0, 0, time.UTC)},
	}
	seen := s.rulePlansForDecisions(withBatchPlanCount(context.Background()), decisions)
	if seen["plan_gate000000"] == nil {
		t.Fatal("the in-memory plan was not pre-warmed")
	}
	s.tasks.mu.Lock()
	delete(s.tasks.plans, "plan_gate000000")
	s.tasks.mu.Unlock()
	seen = s.rulePlansForDecisions(withBatchPlanCount(context.Background()), decisions)
	if p, ok := seen["plan_gate000000"]; !ok || p != nil {
		t.Fatalf("the missing in-memory plan = %v (present %t), want an explicit nil", p, ok)
	}
}
