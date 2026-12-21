package db

import (
	"context"
	"testing"
	"time"
)

func TestTaskPlansWithOpenWriteScopesPositiveAndNegative(t *testing.T) {
	d, ctx := open(t), context.Background()
	for _, id := range []string{"todo-open-scope", "todo-closed-scope", "todo-open-no-scope"} {
		if _, err := d.pool.Exec(ctx, `INSERT INTO todos (id, title) VALUES ($1, $1)`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET done_at=now() WHERE id='todo-closed-scope'`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for _, p := range []struct {
		id, todo, scope string
	}{
		{"plan-open-scope", "todo-open-scope", `,"write_scope":{"paths":["example"]}`},
		{"plan-closed-scope", "todo-closed-scope", `,"write_scope":{"paths":["example"]}`},
		{"plan-no-scope", "todo-open-no-scope", ""},
	} {
		tasks := `[{"todo_id":"` + p.todo + `"` + p.scope + `}]`
		if err := d.CreateTaskPlan(ctx, TaskPlanRow{ID: p.id, Conversation: "conversation", Tasks: []byte(tasks),
			State: "started", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := d.TaskPlansWithOpenWriteScopes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != "plan-open-scope" {
		ids := make([]string, len(rows))
		for i := range rows {
			ids[i] = rows[i].ID
		}
		t.Fatalf("plans=%v, want only plan-open-scope", ids)
	}
}

// The containment prefilters are part of the hot-path SQL on every manager. Exercise all of them against a real
// schema even when no plan matches, so a malformed JSONB predicate cannot hide behind skipped integration tests.
func TestTaskPlanJSONBContainmentQueriesRun(t *testing.T) {
	d, ctx := open(t), context.Background()
	if rows, err := d.TaskPlansWithOpenWriteScopes(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("open write scopes: rows=%d err=%v", len(rows), err)
	}
	if rows, err := d.StartedTaskPlansForTodo(ctx, "missing-todo"); err != nil || len(rows) != 0 {
		t.Fatalf("started plans for todo: rows=%d err=%v", len(rows), err)
	}
	if rows, err := d.TaskPlansQueuedForTodo(ctx, "missing-todo"); err != nil || len(rows) != 0 {
		t.Fatalf("queued plan for todo: rows=%d err=%v", len(rows), err)
	}
	if rows, err := d.TaskPlansQueuedForTodos(ctx, []string{"missing-todo"}); err != nil || len(rows) != 0 {
		t.Fatalf("queued plans for todos: rows=%d err=%v", len(rows), err)
	}
	if rows, err := d.TaskPlansForAutomaticRelease(ctx, "missing-conversation"); err != nil || len(rows) != 0 {
		t.Fatalf("automatic-release plans: rows=%d err=%v", len(rows), err)
	}
}
