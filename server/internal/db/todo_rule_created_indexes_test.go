package db

import (
	"context"
	"io/fs"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	taskPlansCreatedStateIndex = "task_plans_created_state"
	todoDecisionsCreatedIndex  = "todo_decisions_created"
)

func todoRuleCreatedIndexMigration(t *testing.T, pattern string) (string, string) {
	t.Helper()
	files, err := fs.Glob(migrations, "migrations/manager/"+pattern)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("%s: got migrations %v, want exactly one", pattern, files)
	}
	if !migrationName.MatchString(path.Base(files[0])) {
		t.Fatalf("%s is not a valid timestamped migration name", files[0])
	}
	b, err := migrations.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	return files[0], string(b)
}

func TestTodoRuleCreatedIndexesMigrations(t *testing.T) {
	for _, c := range []struct {
		pattern string
		want    string
	}{
		{"*_task_plans_created_state.sql", "CREATE INDEX IF NOT EXISTS task_plans_created_state\n    ON task_plans (created_at, state);"},
		{"*_todo_decisions_created.sql", "CREATE INDEX IF NOT EXISTS todo_decisions_created\n    ON todo_decisions (created_at, id);"},
	} {
		file, sql := todoRuleCreatedIndexMigration(t, c.pattern)
		if !strings.Contains(sql, c.want) {
			t.Errorf("%s: missing statement %q", file, c.want)
		}
		upper := strings.ToUpper(sql)
		for _, forbidden := range []string{"CONCURRENTLY", "ALTER TABLE", "DROP INDEX"} {
			if strings.Contains(upper, forbidden) {
				t.Errorf("%s: contains forbidden %s", file, forbidden)
			}
		}
		statements := 0
		for _, line := range strings.Split(sql, "\n") {
			code, _, _ := strings.Cut(line, "--")
			statements += strings.Count(code, ";")
		}
		if statements != 1 {
			t.Errorf("%s: contains %d statements, want one", file, statements)
		}
	}
}

func TestTodoRuleCreatedIndexesApplyAndRerun(t *testing.T) {
	d, ctx := open(t), context.Background()
	migrationsToCheck := []struct {
		pattern string
		table   string
		index   string
		columns string
	}{
		{"*_task_plans_created_state.sql", "task_plans", taskPlansCreatedStateIndex, "(created_at, state)"},
		{"*_todo_decisions_created.sql", "todo_decisions", todoDecisionsCreatedIndex, "(created_at, id)"},
	}
	for _, c := range migrationsToCheck {
		_, sql := todoRuleCreatedIndexMigration(t, c.pattern)
		for run := 0; run < 2; run++ {
			if _, err := d.pool.Exec(ctx, sql); err != nil {
				t.Fatalf("rerun %s (%d): %v", c.index, run+1, err)
			}
		}
		var definition string
		if err := d.pool.QueryRow(ctx, `SELECT pg_get_indexdef($1::regclass)`, c.index).Scan(&definition); err != nil {
			t.Fatalf("read %s definition: %v", c.index, err)
		}
		if !strings.Contains(definition, c.table) || !strings.Contains(definition, c.columns) {
			t.Errorf("%s: definition %q, want table %s and columns %s", c.index, definition, c.table, c.columns)
		}
	}
	if err := d.migrate(ctx); err != nil {
		t.Fatalf("rerun migration ledger: %v", err)
	}
}

const taskPlansMadeSinceIndexProbeSQL = `SELECT id, conversation, tasks, state, created_at, updated_at FROM task_plans
	WHERE created_at >= $1 AND state IN ('started', 'dismissed') ORDER BY created_at, id`

const todoDecisionsSinceIndexProbeSQL = `SELECT d.id, d.todo_id, d.question, d.choice, d.reason, d.source, d.source_machine,
	d.source_session, d.source_message, COALESCE(d.supersedes_id, ''), d.created_at
	FROM todo_decisions d
	WHERE d.created_at >= $1 AND NOT EXISTS (SELECT 1 FROM todo_decisions n WHERE n.supersedes_id = d.id)
	ORDER BY d.created_at, d.id`

func TestTodoRuleCreatedIndexesQueryPlans(t *testing.T) {
	d, ctx := open(t), context.Background()
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The fixture tables are small; rule out sequential scans so the available index is visible in every plan.
	// Ask whether each index can serve its query, not which plan the costs favour for the rows other tests left in the
	// shared test database: with these off, a sequential scan or a sort still appears when no index avoids it.
	if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off; SET LOCAL enable_sort = off`); err != nil {
		t.Fatal(err)
	}
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name  string
		sql   string
		index string
		order bool
	}{
		{"TaskPlansMadeSince", taskPlansMadeSinceIndexProbeSQL, taskPlansCreatedStateIndex, false},
		{"TodoDecisionsSince", todoDecisionsSinceIndexProbeSQL, todoDecisionsCreatedIndex, true},
	} {
		rows, err := tx.Query(ctx, `EXPLAIN `+c.sql, since)
		if err != nil {
			t.Fatalf("%s EXPLAIN: %v", c.name, err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		plan := strings.Join(lines, "\n")
		t.Logf("%s plan:\n%s", c.name, plan)
		if !strings.Contains(plan, c.index) || strings.Contains(plan, "Seq Scan") {
			t.Errorf("%s does not use %s without a sequential scan:\n%s", c.name, c.index, plan)
		}
		if c.order && strings.Contains(plan, "Sort") {
			t.Errorf("%s still sorts despite %s:\n%s", c.name, c.index, plan)
		}
	}
}
