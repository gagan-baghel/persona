//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// memRuntimeLoopStore extends memBlockerStore with in-memory task_plans and feed support
// so task_plan + startPlan + todo_blockers can be exercised end-to-end without Postgres.
type memRuntimeLoopStore struct {
	*memBlockerStore
	pmu   sync.Mutex
	plans map[string]db.TaskPlanRow
}

func newMemRuntimeLoopStore() *memRuntimeLoopStore {
	return &memRuntimeLoopStore{
		memBlockerStore: newMemBlockerStore(), plans: make(map[string]db.TaskPlanRow),
	}
}

func (m *memRuntimeLoopStore) CreateTaskPlan(_ context.Context, r db.TaskPlanRow) error {
	m.pmu.Lock()
	defer m.pmu.Unlock()
	m.plans[r.ID] = r
	return nil
}

func (m *memRuntimeLoopStore) TaskPlan(_ context.Context, id string) (*db.TaskPlanRow, error) {
	m.pmu.Lock()
	defer m.pmu.Unlock()
	r, ok := m.plans[id]
	if !ok {
		return nil, nil
	}
	cp := r
	return &cp, nil
}

func (m *memRuntimeLoopStore) TaskPlans(_ context.Context, conv string) ([]db.TaskPlanRow, error) {
	m.pmu.Lock()
	defer m.pmu.Unlock()
	var out []db.TaskPlanRow
	for _, r := range m.plans {
		if conv == "" || r.Conversation == conv {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memRuntimeLoopStore) TaskPlansByID(_ context.Context, ids []string) ([]db.TaskPlanRow, error) {
	m.pmu.Lock()
	defer m.pmu.Unlock()
	var out []db.TaskPlanRow
	for _, id := range ids {
		if r, ok := m.plans[id]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memRuntimeLoopStore) UpdateTaskPlan(_ context.Context, id, from, to string, tasks json.RawMessage, at time.Time) (bool, error) {
	m.pmu.Lock()
	defer m.pmu.Unlock()
	r, ok := m.plans[id]
	if !ok || (from != "" && r.State != from) {
		return false, nil
	}
	r.State = to
	r.Tasks = append([]byte(nil), tasks...)
	r.UpdatedAt = at
	m.plans[id] = r
	return true, nil
}

func (m *memRuntimeLoopStore) AppendFeed(context.Context, db.FeedRow) error { return nil }

// holdTodoBlockerSweep keeps superviseWatch from queuing its background blocker sweep (queueTodoBlockerSweep, #17767)
// for the rest of t, as if one were already running. A test of the targeted reconciliation a close runs must not race a
// full sweep that resolves the same blocker first and wakes the dependent from its own goroutine (#17942).
func holdTodoBlockerSweep(t *testing.T, s *Service) {
	t.Helper()
	if !s.blockerReconcile.sweep.CompareAndSwap(false, true) {
		t.Fatal("a blocker sweep is already running")
	}
	t.Cleanup(func() { s.blockerReconcile.sweep.Store(false) })
}

func TestTodosV2RuntimeLoopsPRStatusEventAndBlockedByPREndToEnd(t *testing.T) {
	st := newMemRuntimeLoopStore()
	s, f := newQuietServiceOn(t, st)
	s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
	s.briefsOptional = true
	ctx := context.Background()

	f.mu.Lock()
	f.devices = []Device{{ID: "mac", Name: "Mac", Online: true}}
	f.mu.Unlock()

	const prURL1 = "https://github.com/nwverse/persona/pull/77"
	const prURL2 = "https://github.com/nwverse/persona/pull/88"

	// 1. todo_create with blocked_by_pr persists normalized external_pr blocker under todos_v2=true.
	createArgs, _ := json.Marshal(map[string]any{
		"title":         "Follow-up after PR 77",
		"blocked_by_pr": []string{prURL1 + "/", prURL1}, // duplicate with trailing slash -> deduped to 1
	})
	out, err := s.toolTodo(ctx, "mac", "conv1", "todo_create", createArgs)
	if err != nil {
		t.Fatalf("todo_create with blocked_by_pr: %v", err)
	}
	if !strings.Contains(out, "Created:") {
		t.Fatalf("unexpected todo_create output: %s", out)
	}

	active, err := st.ListActiveTodoBlockers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 1 || active[0].Kind != todoBlockerKindPRMerged || active[0].TargetRef != prURL1 {
		t.Fatalf("expected 1 normalized external_pr blocker for %s, got %+v", prURL1, active)
	}
	waiterTodoID := active[0].TodoID

	var unblocked []string
	s.setTodoBlockerUnblockedHook(func(_ context.Context, todoID string) {
		unblocked = append(unblocked, todoID)
	})

	// Create an upstream task tracking prURL1 and deliver a merged status via applyPRStatus.
	upstream, err := s.createTodo(ctx, "Upstream PR 77", "", "conv1", "")
	if err != nil {
		t.Fatal(err)
	}
	s.setTaskStageOn(ctx, upstream.ID, "review", "", "", false, prURL1)

	now := time.Now().UTC()
	if err := s.applyPRStatus(ctx, todoNow(s, upstream.ID), TodoPRStatus{
		URL: prURL1, State: "merged", CheckedAt: now,
	}); err != nil {
		t.Fatalf("applyPRStatus: %v", err)
	}

	// Targeted fast-path must have resolved the blocker and fired the wake immediately.
	if len(unblocked) != 1 || unblocked[0] != waiterTodoID {
		t.Fatalf("expected applyPRStatus(merged) to unblock %s immediately, got %+v", waiterTodoID, unblocked)
	}
	rem, err := st.ListActiveTodoBlockersByTarget(ctx, prURL1)
	if err != nil {
		t.Fatal(err)
	}
	if len(rem) != 0 {
		t.Fatalf("expected blocker for %s to be resolved, still active: %+v", prURL1, rem)
	}
	s.supervise.mu.Lock()
	sig, hasWake := s.supervise.pending[waiterTodoID+"|"+sigBlockersUnblocked]
	s.supervise.mu.Unlock()
	if !hasWake || sig.Key == "" {
		t.Fatalf("expected blockers_unblocked wake for %s, got has=%t sig=%+v", waiterTodoID, hasWake, sig)
	}

	// 2. task_plan with blocked_by_pr persists external_pr blocker and wakes on periodic superviseWatch fallback sweep.
	planArgs, _ := json.Marshal(map[string]any{
		"tasks": []map[string]any{
			{
				"title": "Deploy after external PR 88", "prompt": "Run post-merge deployment checks", "role": "worker", "readonly": true,
				"machine": "mac", "cwd": "/work/app", "blocked_by_pr": []string{prURL2},
			},
		},
	})
	planOut, err := s.toolTaskPlanFrom(ctx, "mac", "conv1", planArgs)
	if err != nil {
		t.Fatalf("task_plan with blocked_by_pr: %v", err)
	}
	// Wait for any auto-started plan task to finish linking, or start it if it remained open.
	plans, err := st.TaskPlans(ctx, "conv1")
	if err != nil || len(plans) == 0 {
		t.Fatalf("expected saved plan for conv1, tool output=%s err=%v", planOut, err)
	}
	var planTodoID string
	if plans[0].State == planOpen {
		startedPlan, err := s.startPlan(ctx, plans[0].ID, nil, false)
		if err != nil {
			t.Fatalf("startPlan: %v", err)
		}
		planTodoID = startedPlan.Tasks[0].TodoID
	} else {
		var savedTasks []PlanTask
		if err := json.Unmarshal(plans[0].Tasks, &savedTasks); err != nil {
			t.Fatal(err)
		}
		if len(savedTasks) > 0 {
			planTodoID = savedTasks[0].TodoID
		}
	}
	waitFor(t, "plan task dispatch to settle", func() bool { return s.taskStarting.Load() == 0 })
	if planTodoID == "" {
		t.Fatalf("expected started plan task to have TodoID: plan=%+v", plans[0])
	}

	activePR2, err := st.ListActiveTodoBlockersByTarget(ctx, prURL2)
	if err != nil {
		t.Fatal(err)
	}
	if len(activePR2) != 1 || activePR2[0].TodoID != planTodoID {
		t.Fatalf("expected active external_pr blocker on %s for %s, got %+v", planTodoID, prURL2, activePR2)
	}

	// Install PR fetcher reporting prURL2 merged, then run periodic superviseWatch fallback sweep.
	s.setTodoBlockerPRFetcher(func(_ context.Context, targetRef string) (todoBlockerPRFact, bool) {
		if targetRef == prURL2 {
			return todoBlockerPRFact{URL: prURL2, State: "merged", Merged: true, CheckedAt: time.Now()}, true
		}
		return todoBlockerPRFact{}, false
	})
	s.superviseWatch(ctx, time.Now())

	waitForCondition(t, 3*time.Second, "blocker observer to reconcile PR", func() bool {
		return !s.blockerReconcile.sweep.Load()
	})
	if len(unblocked) != 2 || unblocked[1] != planTodoID {
		t.Fatalf("expected periodic superviseWatch fallback sweep to unblock %s, got %+v", planTodoID, unblocked)
	}
	activeAfter, err := st.ListActiveTodoBlockersByTarget(ctx, prURL2)
	if err != nil {
		t.Fatal(err)
	}
	if len(activeAfter) != 0 {
		t.Fatalf("expected blocker for %s resolved after superviseWatch, got %+v", prURL2, activeAfter)
	}
}

func TestTodosV2RuntimeLoopsBlockedByPRValidation(t *testing.T) {
	st := newMemBlockerStore()
	s, f := newQuietServiceOn(t, st)
	s.briefsOptional = true
	ctx := context.Background()

	f.mu.Lock()
	f.devices = []Device{{ID: "mac", Name: "Mac", Online: true}}
	f.mu.Unlock()

	// Non-https URL must be rejected on todo_create.
	badArgs, _ := json.Marshal(map[string]any{
		"title":         "Bad PR URL",
		"blocked_by_pr": []string{"http://github.com/org/repo/pull/1"},
	})
	if _, err := s.toolTodo(ctx, "mac", "conv1", "todo_create", badArgs); err == nil {
		t.Fatal("expected non-https blocked_by_pr URL to be rejected on todo_create")
	}

	// More than 20 URLs must be rejected on task_plan.
	tooMany := make([]string, 21)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("https://github.com/org/repo/pull/%d", i+1)
	}
	planBadArgs, _ := json.Marshal(map[string]any{
		"tasks": []map[string]any{
			{
				"title": "Too many PR blockers", "prompt": "Do work", "role": "worker", "machine": "mac", "cwd": "/work/app",
				"blocked_by_pr": tooMany,
			},
		},
	})
	if _, err := s.toolTaskPlanFrom(ctx, "mac", "conv1", planBadArgs); err == nil {
		t.Fatal("expected >20 blocked_by_pr URLs to be rejected on task_plan")
	}
}

func TestTodosV2RuntimeLoopsReconcileWithSavedOptOut(t *testing.T) {
	st := newMemRuntimeLoopStore()
	s, f := newQuietServiceOn(t, st)
	s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
	s.briefsOptional = true
	setTodosV2Enabled(t, s, false)
	ctx := context.Background()

	f.mu.Lock()
	f.devices = []Device{{ID: "mac", Name: "Mac", Online: true}}
	f.mu.Unlock()

	const prURL = "https://github.com/nwverse/persona/pull/99"

	task := setupSupervisedRecoveryTask(t, s, f, "Flag-off task", "s-off-loop", "assistant", []string{"Done."})
	if _, err := st.UpsertTodoBlocker(ctx, db.TodoBlockerRow{
		ID: "blk_off_1", TodoID: task.ID, Kind: todoBlockerKindPRMerged, TargetRef: prURL, State: db.TodoBlockerStateActive,
	}); err != nil {
		t.Fatal(err)
	}
	s.setTodoBlockerPRFetcher(func(_ context.Context, _ string) (todoBlockerPRFact, bool) {
		return todoBlockerPRFact{}, false
	})

	s.superviseWatch(ctx, time.Now())

	s.setTaskStageOn(ctx, task.ID, "review", "", "", false, prURL)
	if err := s.applyPRStatus(ctx, todoNow(s, task.ID), TodoPRStatus{
		URL: prURL, State: "merged", CheckedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("applyPRStatus: %v", err)
	}

	if rows, err := st.ListTodoBlockersByTodo(ctx, task.ID); err != nil || len(rows) != 1 || rows[0].State != db.TodoBlockerStateSatisfied {
		t.Fatalf("merged PR did not settle the persisted wait with a saved opt-out: %+v, %v", rows, err)
	}
}
