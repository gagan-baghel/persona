//go:build !assistant_shard || assistant_todo

package assistant

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/db"
)

func TestTodoCreateBlockerBindingsPostgres(t *testing.T) {
	freshDatabases(t) // adds a constraint that refuses a write
	ctx := t.Context()
	dsn := newMigratedDatabase(t, db.ManagerSet)
	st, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	s, _ := newQuietServiceTimed(t, st, heldSuperviseTimings())
	root := createRequestAndPiece(t, s, "", "Release", "", "", nil)
	prereq := createRequestAndPiece(t, s, "", "Build", "", root.ID, nil)
	const title, pr = "Ship", "https://github.com/example/app/pull/100"
	args, _ := json.Marshal(map[string]any{
		"title": title, "part_of": root.ID, "after": []string{prereq.ID}, "blocked_by_pr": []string{pr},
	})
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "ALTER TABLE todo_blockers ADD CONSTRAINT test_no_dependency CHECK (kind <> 'todo_done')"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.toolTodoCreate(ctx, "server", "conv1", args); err == nil {
		t.Fatal("a rejected dependency insert must fail creation")
	}
	var rows int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM todos WHERE title = $1", title).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("to-do survived a failed blocker write: rows=%d err=%v", rows, err)
	}
	if got := findTodoByTitleForTest(s, title); got.ID != "" {
		t.Fatalf("an uncommitted to-do was published: %s", got.ID)
	}
	if _, err := conn.Exec(ctx, "ALTER TABLE todo_blockers DROP CONSTRAINT test_no_dependency"); err != nil {
		t.Fatal(err)
	}
	var callers sync.WaitGroup
	for range 2 {
		callers.Go(func() {
			if _, err := s.toolTodoCreate(ctx, "server", "conv1", args); err != nil {
				t.Error(err)
			}
		})
	}
	callers.Wait()
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM todos WHERE title = $1", title).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("repeated create committed %d to-dos, err=%v", rows, err)
	}
	item := findTodoByTitleForTest(s, title)
	blockers, err := st.ListTodoBlockersByTodo(ctx, item.ID)
	if err != nil || len(blockers) != 2 {
		t.Fatalf("expected both declared blocker bindings, got %+v, err=%v", blockers, err)
	}
	if _, err := s.reconcileTodoBlockersForPR(ctx, TodoPRStatus{URL: pr, State: "merged", CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if out, err := s.toolTodoCreate(ctx, "server", "conv1", args); err != nil || !strings.Contains(out, "Already there") {
		t.Fatalf("exact retry did not deduplicate: %q, err=%v", out, err)
	}
	if active, err := st.ListActiveTodoBlockersByTarget(ctx, pr); err != nil || len(active) != 0 {
		t.Fatalf("exact retry reactivated a cleared wait: %+v, err=%v", active, err)
	}
	conflict, _ := json.Marshal(map[string]any{"title": title, "blocked_by_pr": []string{"https://github.com/example/app/pull/101"}})
	if _, err := s.toolTodoCreate(ctx, "server", "conv1", conflict); err == nil || !strings.Contains(err.Error(), item.ID) {
		t.Fatalf("same-title create silently lost a different blocker: %v", err)
	}
}
