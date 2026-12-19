//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/topology"
	"github.com/nwverse/persona/server/internal/db"
)

func TestTodoBlockerReadinessRejectsUnavailablePrerequisites(t *testing.T) {
	ctx := t.Context()
	s, _ := newQuietServiceOn(t, newMemBlockerStore())
	candidate := mustCreateTodo(t, ctx, s, "Publish results", "")
	at := time.Now().UTC()
	for _, tc := range []struct {
		name      string
		upstream  *Todo
		satisfied bool
	}{
		{name: "missing"},
		{name: "cancelled", upstream: &Todo{DoneAt: &at, DoneBy: db.DoneByCancelled}},
		{name: "legacy review cancellation", upstream: &Todo{DoneAt: &at, DoneBy: db.DoneByReview,
			Supervision: &Supervision{State: reviewCancelled}}},
		{name: "failed start", upstream: &Todo{DoneAt: &at, StartError: "Launcher failed"}},
		{name: "ordinary completion", upstream: &Todo{DoneAt: &at}, satisfied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const sourceID = "prerequisite"
			if tc.upstream != nil {
				upstream := *tc.upstream
				upstream.ID = sourceID
				s.todos.mu.Lock()
				s.todos.todos[sourceID] = &upstream
				s.todos.mu.Unlock()
			}
			for _, legacy := range []bool{false, true} {
				edge := db.TodoBlockerRow{ID: "edge", TodoID: candidate.ID, Kind: topology.TodoDone,
					TargetRef: sourceID, State: db.TodoBlockerStateSatisfied, LegacyAfter: legacy}
				observed, _, err := s.blockerObservation(ctx, edge, nil)
				if err != nil || (!observed.IsZero()) != tc.satisfied {
					t.Fatalf("observation with legacy_after=%v: at=%v, err=%v", legacy, observed, err)
				}
				got, err := s.evaluateTodoReadiness(ctx, candidate, PlanTask{}, []db.TodoBlockerRow{edge})
				if err != nil || got.ready() != tc.satisfied {
					t.Fatalf("readiness with legacy_after=%v: %+v, err=%v", legacy, got, err)
				}
			}
		})
	}
}

func TestTodosV2BlockersExternalPRAutoWakeAndSharedAggregation(t *testing.T) {
	st := newMemBlockerStore()
	s, _ := newQuietServiceOn(t, st)
	ctx := context.Background()

	prereq := mustCreateTodo(t, ctx, s, "Upstream fix", "")
	todoA := mustCreateTodo(t, ctx, s, "Resume after PR merge", "")
	todoB := mustCreateTodo(t, ctx, s, "Resume after PR merge and prereq", "")

	prURL := "https://github.com/example/repo/pull/777"
	mustUpsertTodoBlocker(t, ctx, st, db.TodoBlockerRow{
		ID: "blk_a_pr", TodoID: todoA.ID, Kind: todoBlockerKindPRMerged, TargetRef: prURL,
	})
	mustUpsertTodoBlocker(t, ctx, st, db.TodoBlockerRow{
		ID: "blk_b_pr", TodoID: todoB.ID, Kind: todoBlockerKindPRMerged, TargetRef: prURL,
	})
	mustUpsertTodoBlocker(t, ctx, st, db.TodoBlockerRow{
		ID: "blk_b_dep", TodoID: todoB.ID, Kind: todoBlockerKindTodoDone, TargetRef: prereq.ID,
	})

	var mu sync.Mutex
	var wokeIDs []string
	s.setTodoBlockerUnblockedHook(func(_ context.Context, todoID string) {
		mu.Lock()
		wokeIDs = append(wokeIDs, todoID)
		mu.Unlock()
	})

	// While PR is open, nothing resolves and both todos aggregate under prURL.
	sum1, err := s.reconcilePersistedTodoBlockers(ctx, "")
	if err != nil {
		t.Fatalf("reconcile open: %v", err)
	}
	if len(sum1.ResolvedIDs) != 0 || len(sum1.UnblockedTodoIDs) != 0 {
		t.Fatalf("expected nothing resolved while PR open, got %+v", sum1)
	}
	if len(sum1.SharedGroups) != 1 || sum1.SharedGroups[0].TargetRef != prURL || sum1.SharedGroups[0].Count != 2 {
		t.Fatalf("expected shared blocker group on %s with count 2, got %+v", prURL, sum1.SharedGroups)
	}

	// A targeted observation resolves both PR edges and wakes only the ready to-do.
	sum2, err := s.reconcileTodoBlockersForPR(ctx, TodoPRStatus{URL: prURL, State: "merged", CheckedAt: time.Now()})
	if err != nil {
		t.Fatalf("reconcile merged PR: %v", err)
	}
	if !reflect.DeepEqual(sum2.ResolvedIDs, []string{"blk_a_pr", "blk_b_pr"}) {
		t.Fatalf("ResolvedIDs = %v, want [blk_a_pr blk_b_pr]", sum2.ResolvedIDs)
	}
	if !reflect.DeepEqual(sum2.UnblockedTodoIDs, []string{todoA.ID}) {
		t.Fatalf("UnblockedTodoIDs = %v, want [%s]", sum2.UnblockedTodoIDs, todoA.ID)
	}
	wantResolvedTodos := []string{todoA.ID, todoB.ID}
	slices.Sort(wantResolvedTodos)
	if !reflect.DeepEqual(sum2.resolvedTodoIDs, wantResolvedTodos) {
		t.Fatalf("resolvedTodoIDs = %v, want all resolved todos %v", sum2.resolvedTodoIDs, wantResolvedTodos)
	}
	mu.Lock()
	gotWoke := append([]string(nil), wokeIDs...)
	mu.Unlock()
	if !reflect.DeepEqual(gotWoke, []string{todoA.ID}) {
		t.Fatalf("wokeIDs = %v, want [%s]", gotWoke, todoA.ID)
	}

	// Once prereq finishes, full sweep resolves blk_b_dep and wakes todoB.
	doneNow := time.Now().UTC()
	s.todos.mu.Lock()
	s.todos.todos[prereq.ID].DoneAt = &doneNow
	s.todos.mu.Unlock()
	sum3, err := s.reconcilePersistedTodoBlockers(ctx, "")
	if err != nil {
		t.Fatalf("reconcile prereq done: %v", err)
	}
	if !reflect.DeepEqual(sum3.ResolvedIDs, []string{"blk_b_dep"}) {
		t.Fatalf("ResolvedIDs = %v, want [blk_b_dep]", sum3.ResolvedIDs)
	}
	if !reflect.DeepEqual(sum3.UnblockedTodoIDs, []string{todoB.ID}) {
		t.Fatalf("UnblockedTodoIDs = %v, want [%s]", sum3.UnblockedTodoIDs, todoB.ID)
	}
}
