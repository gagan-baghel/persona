//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func findTodoByTitleForTest(s *Service, title string) Todo {
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()
	for _, td := range s.todos.todos {
		if td.Title == title {
			return copyTodoLocked(td)
		}
	}
	return Todo{}
}

func TestTodosV2AfterBindingsTodoCreateAndFlagBypass(t *testing.T) {
	ctx := context.Background()

	t.Run("todos_v2_on_binds_completion_with_legacy_inputs", func(t *testing.T) {
		st := newMemBlockerQueueStore()
		f := newFakeHub().withMachine()
		s := newServiceOn(t, f, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}

		root, err := s.createPlainTodo(ctx, "Parent goal", "", db.TodoEdit{}, nil)
		if err != nil {
			t.Fatalf("create root: %v", err)
		}
		dep, err := s.createPlainTodo(ctx, "Upstream step", "", db.TodoEdit{PartOf: &root.ID}, nil)
		if err != nil {
			t.Fatalf("create dep: %v", err)
		}

		args, _ := json.Marshal(map[string]any{
			"title": "Downstream step", "part_of": root.ID, "after": []string{dep.ID}, "unlock_stage": "retired_stage",
			"unlock_contracts": []string{"api_v1"},
		})
		if _, err := s.toolTodoCreate(ctx, "m1", "conv1", args); err != nil {
			t.Fatalf("toolTodoCreate: %v", err)
		}

		child := findTodoByTitleForTest(s, "Downstream step")
		if child.ID == "" {
			t.Fatal("expected created downstream todo")
		}
		if len(child.After) != 1 || child.After[0] != dep.ID {
			t.Fatalf("expected Todo.After=%v, got %v", []string{dep.ID}, child.After)
		}

		rows, err := st.ListTodoBlockersByTodo(ctx, child.ID)
		if err != nil {
			t.Fatalf("ListTodoBlockersByTodo: %v", err)
		}
		if len(rows) != 1 {
			t.Fatalf("expected 1 dependency row, got %+v", rows)
		}
		if rows[0].Kind != todoBlockerKindTodoDone || rows[0].TargetRef != dep.ID || rows[0].State != db.TodoBlockerStateActive {
			t.Fatalf("unexpected dependency row: %+v", rows[0])
		}
	})

	t.Run("todos_v2_off_still_binds_legacy_after", func(t *testing.T) {
		st := newMemBlockerQueueStore()
		f := newFakeHub().withMachine()
		s := newServiceOn(t, f, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		setTodosV2Enabled(t, s, false)

		root, err := s.createPlainTodo(ctx, "Legacy parent", "", db.TodoEdit{}, nil)
		if err != nil {
			t.Fatalf("create root: %v", err)
		}
		dep, err := s.createPlainTodo(ctx, "Legacy dep", "", db.TodoEdit{PartOf: &root.ID}, nil)
		if err != nil {
			t.Fatalf("create dep: %v", err)
		}

		args, _ := json.Marshal(map[string]any{
			"title": "Legacy child", "part_of": root.ID, "after": []string{dep.ID}, "unlock_stage": "pr_open",
			"unlock_contracts": []string{"api_v1"},
		})
		if _, err := s.toolTodoCreate(ctx, "m1", "conv1", args); err != nil {
			t.Fatalf("toolTodoCreate with todos_v2=false: %v", err)
		}

		child := findTodoByTitleForTest(s, "Legacy child")
		if child.ID == "" || len(child.After) != 1 || child.After[0] != dep.ID {
			t.Fatalf("expected Todo.After preserved under todos_v2=false, got %+v", child)
		}
		rows, err := st.ListActiveTodoBlockers(ctx)
		if err != nil {
			t.Fatalf("ListActiveTodoBlockers: %v", err)
		}
		if len(rows) != 1 || rows[0].TargetRef != dep.ID || !rows[0].LegacyAfter {
			t.Fatalf("expected a stored After binding with Labs off, got %+v", rows)
		}
	})
}

func TestTodosV2AfterBindingsWithLegacyPlans(t *testing.T) {
	ctx := context.Background()

	t.Run("saved_plan_binds_completion", func(t *testing.T) {
		st := newMemBlockerQueueStore()
		f := newFakeHub().withMachine()
		s := newServiceOn(t, f, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		s.briefsOptional = true

		root, err := s.createPlainTodo(ctx, "Plan root", "", db.TodoEdit{}, nil)
		if err != nil {
			t.Fatalf("create root: %v", err)
		}
		dep, err := s.createPlainTodo(ctx, "Plan prereq", "", db.TodoEdit{PartOf: &root.ID}, nil)
		if err != nil {
			t.Fatalf("create dep: %v", err)
		}

		planArgs, _ := json.Marshal(map[string]any{
			"tasks": []map[string]any{
				{
					"title": "Staged planned task", "prompt": "build ui", "machine": "server", "cwd": "/tmp", "role": "worker",
					"part_of": root.ID, "after": []string{dep.ID}, "unlock_stage": "retired_stage", "unlock_contracts": []string{"dto_v1"},
				},
			},
		})
		if _, err := s.toolTaskPlanFrom(ctx, "server", "conv1", planArgs); err != nil {
			t.Fatalf("toolTaskPlanFrom: %v", err)
		}

		var planID string
		st.planMu.Lock()
		for id := range st.plans {
			planID = id
		}
		st.planMu.Unlock()
		if planID == "" {
			t.Fatal("expected saved plan")
		}

		started, err := s.startPlan(ctx, planID, nil, false)
		if err != nil {
			t.Fatalf("startPlan: %v", err)
		}
		if len(started.Tasks) != 1 || started.Tasks[0].TodoID == "" {
			t.Fatalf("expected started task with TodoID, got %+v", started.Tasks)
		}
		todoID := started.Tasks[0].TodoID

		rows, err := st.ListTodoBlockersByTodo(ctx, todoID)
		if err != nil {
			t.Fatalf("ListTodoBlockersByTodo: %v", err)
		}
		if len(rows) != 1 || rows[0].Kind != todoBlockerKindTodoDone || rows[0].TargetRef != dep.ID {
			t.Fatalf("expected todo_done dependency from task_plan, got %+v", rows)
		}
	})

	t.Run("saved_plan_keeps_legacy_metadata_after_service_recreation", func(t *testing.T) {
		st := todoTestDB(t)
		f := newFakeHub().withMachine()
		first := newServiceOn(t, f, st)
		first.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}

		root, err := first.createPlainTodo(ctx, "Persisted plan root", "", db.TodoEdit{}, nil)
		if err != nil {
			t.Fatalf("create root: %v", err)
		}
		dep, err := first.createPlainTodo(ctx, "Persisted plan prereq", "", db.TodoEdit{PartOf: &root.ID}, nil)
		if err != nil {
			t.Fatalf("create dep: %v", err)
		}
		planArgs, _ := json.Marshal(map[string]any{
			"tasks": []map[string]any{{
				"title": "Persisted staged task", "prompt": "build ui", "machine": "server", "cwd": "/tmp", "role": "worker",
				"part_of": root.ID, "after": []string{dep.ID}, "unlock_stage": "pr_open", "unlock_contracts": []string{"dto_v1"},
			}},
		})
		if _, err := first.toolTaskPlanFrom(ctx, "server", "conv1", planArgs); err != nil {
			t.Fatalf("toolTaskPlanFrom: %v", err)
		}
		plans, err := first.conversationPlans(ctx, "conv1")
		if err != nil || len(plans) != 1 {
			t.Fatalf("expected one saved plan, got %v, err=%v", plans, err)
		}
		planID := plans[0].ID

		// Reload the plan and its legacy JSON fields from PostgreSQL.
		second := newServiceOn(t, f, st)
		second.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		if err := second.ensureTodosLoaded(ctx); err != nil {
			t.Fatalf("ensureTodosLoaded: %v", err)
		}
		persisted, err := second.loadPlan(ctx, planID)
		if err != nil {
			t.Fatalf("loadPlan: %v", err)
		}
		if len(persisted.Tasks) != 1 || persisted.Tasks[0].UnlockStage != "pr_open" ||
			len(persisted.Tasks[0].UnlockContracts) != 1 || persisted.Tasks[0].UnlockContracts[0] != "dto_v1" {
			t.Fatalf("saved stage context did not survive recreation: %+v", persisted.Tasks)
		}
		started, err := second.startPlan(ctx, planID, nil, false)
		if err != nil {
			t.Fatalf("startPlan after recreation: %v", err)
		}
		if len(started.Tasks) != 1 || started.Tasks[0].TodoID == "" {
			t.Fatalf("expected started task with TodoID, got %+v", started.Tasks)
		}
		rows, err := st.ListTodoBlockersByTodo(ctx, started.Tasks[0].TodoID)
		if err != nil {
			t.Fatalf("ListTodoBlockersByTodo: %v", err)
		}
		if len(rows) != 1 || rows[0].Kind != todoBlockerKindTodoDone {
			t.Fatalf("expected persisted todo_done blocker, got %+v", rows)
		}
	})

	t.Run("todos_v2_off_keeps_after_advisory", func(t *testing.T) {
		st := newMemBlockerQueueStore()
		f := newFakeHub().withMachine()
		s := newServiceOn(t, f, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		s.briefsOptional = true
		setTodosV2Enabled(t, s, false)

		root, err := s.createPlainTodo(ctx, "Legacy plan root", "", db.TodoEdit{}, nil)
		if err != nil {
			t.Fatalf("create root: %v", err)
		}
		dep, err := s.createPlainTodo(ctx, "Legacy plan prereq", "", db.TodoEdit{PartOf: &root.ID}, nil)
		if err != nil {
			t.Fatalf("create dep: %v", err)
		}

		planArgs, _ := json.Marshal(map[string]any{
			"tasks": []map[string]any{
				{
					"title": "Legacy planned task", "prompt": "build ui", "machine": "server", "cwd": "/tmp", "role": "worker",
					"part_of": root.ID, "after": []string{dep.ID}, "unlock_stage": "pr_open", "unlock_contracts": []string{"dto_v1"},
				},
			},
		})
		if _, err := s.toolTaskPlanFrom(ctx, "server", "conv1", planArgs); err != nil {
			t.Fatalf("toolTaskPlanFrom todos_v2=false: %v", err)
		}
		var planID string
		st.planMu.Lock()
		for id := range st.plans {
			planID = id
		}
		st.planMu.Unlock()
		if _, err := s.startPlan(ctx, planID, nil, false); err != nil {
			t.Fatalf("startPlan todos_v2=false: %v", err)
		}
		rows, err := st.ListActiveTodoBlockers(ctx)
		if err != nil {
			t.Fatalf("ListActiveTodoBlockers: %v", err)
		}
		if len(rows) != 1 || rows[0].TargetRef != dep.ID || !rows[0].LegacyAfter {
			t.Fatalf("expected a stored After binding with Labs off, got %+v", rows)
		}
	})
}

func TestTodosV2AfterBindingsReorganizeKeepsPrerequisitesAndExplicitPR(t *testing.T) {
	ctx := context.Background()
	st := newMemBlockerQueueStore()
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, st)
	s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}

	root1, err := s.createPlainTodo(ctx, "Root 1", "", db.TodoEdit{}, nil)
	if err != nil {
		t.Fatalf("create root1: %v", err)
	}
	root2, err := s.createPlainTodo(ctx, "Root 2", "", db.TodoEdit{}, nil)
	if err != nil {
		t.Fatalf("create root2: %v", err)
	}
	dep1, err := s.createPlainTodo(ctx, "Dep 1", "", db.TodoEdit{PartOf: &root1.ID}, nil)
	if err != nil {
		t.Fatalf("create dep1: %v", err)
	}
	dep2, err := s.createPlainTodo(ctx, "Dep 2", "", db.TodoEdit{PartOf: &root1.ID}, nil)
	if err != nil {
		t.Fatalf("create dep2: %v", err)
	}

	extPR := "https://github.com/example/upstream/pull/77"
	args, _ := json.Marshal(map[string]any{
		"title": "Child with mixed blockers", "part_of": root1.ID, "after": []string{dep1.ID, dep2.ID}, "blocked_by_pr": []string{extPR},
	})
	if _, err := s.toolTodoCreate(ctx, "m1", "conv1", args); err != nil {
		t.Fatalf("toolTodoCreate: %v", err)
	}

	child := findTodoByTitleForTest(s, "Child with mixed blockers")
	if child.ID == "" {
		t.Fatal("expected child todo")
	}

	if _, err := s.reorganizeTodos(ctx, todoReorganizeRequest{
		IDs: []string{child.ID}, PartOf: &root2.ID,
	}); err != nil {
		t.Fatalf("reorganizeTodos: %v", err)
	}

	rows, err := st.ListTodoBlockersByTodo(ctx, child.ID)
	if err != nil {
		t.Fatalf("ListTodoBlockersByTodo: %v", err)
	}
	byKey := make(map[string]db.TodoBlockerRow, len(rows))
	for _, r := range rows {
		byKey[r.Kind+"|"+r.TargetRef] = r
	}
	if r := byKey[todoBlockerKindTodoDone+"|"+dep1.ID]; r.State != db.TodoBlockerStateActive {
		t.Fatalf("expected dep1 dependency to stay active, got %+v", r)
	}
	if r := byKey[todoBlockerKindTodoDone+"|"+dep2.ID]; r.State != db.TodoBlockerStateActive {
		t.Fatalf("expected dep2 dependency to stay active, got %+v", r)
	}
	if r := byKey[todoBlockerKindPRMerged+"|"+extPR]; r.State != db.TodoBlockerStateActive {
		t.Fatalf("expected external_pr blocker to stay active untouched, got %+v", r)
	}
}

func TestTodosV2AfterBindingsSigTodoReadyIncludesUpstreamPRLinks(t *testing.T) {
	ctx := context.Background()
	st := newMemBlockerQueueStore()
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, st)
	s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}

	root, err := s.createPlainTodo(ctx, "Release train", "", db.TodoEdit{}, nil)
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	dep, err := s.createPlainTodo(ctx, "Upstream PR task", "", db.TodoEdit{PartOf: &root.ID}, nil)
	if err != nil {
		t.Fatalf("create dep: %v", err)
	}
	child, err := s.createPlainTodo(ctx, "Downstream deploy task", "", db.TodoEdit{
		PartOf: &root.ID, After: &[]string{dep.ID},
	}, nil)
	if err != nil {
		t.Fatalf("create child: %v", err)
	}

	prURL := "https://github.com/example/service/pull/512"
	done := true
	if _, err := s.editTodo(ctx, dep.ID, db.TodoEdit{Done: &done}); err != nil {
		t.Fatalf("complete dep: %v", err)
	}
	s.todos.mu.Lock()
	if cur := s.todos.todos[dep.ID]; cur != nil {
		cur.PRURL = prURL
		cur.PRStatus = &TodoPRStatus{URL: prURL, State: "merged"}
	}
	s.todos.mu.Unlock()

	s.evaluateTodoAfterDependents(ctx, dep.ID)

	s.supervise.mu.Lock()
	sig, ok := s.supervise.pending[child.ID+"|"+sigTodoReady]
	s.supervise.mu.Unlock()
	if !ok {
		t.Fatalf("expected sigTodoReady pending for %s", child.ID)
	}
	entry, valid, retry := s.digestEntryChecked(ctx, sig, "")
	if !valid || retry || !strings.Contains(entry.Detail, prURL) {
		t.Fatalf("expected the readiness digest to contain upstream PR URL %q, got %q", prURL, entry.Detail)
	}
}
