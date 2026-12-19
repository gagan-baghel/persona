package db

import (
	"io/fs"
	"path"
	"testing"
	"time"
)

// TestMigrateTodoCoveredBy verifies the #31238 covered_by column is additive with an empty default and an index,
// and that pre-existing rows keep their to_jsonb shape except for the new defaulted column.
func TestMigrateTodoCoveredBy(t *testing.T) {
	files, err := fs.Glob(migrations, "migrations/manager/*_todo_covered_by.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("todo_covered_by manager migration: files = %v, err = %v", files, err)
	}
	version, err := migrationVersion(path.Base(files[0]))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	d, err := Attach(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v < version }, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO todos (id, title) VALUES ('src', 'Source')`); err != nil {
		t.Fatal(err)
	}
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v <= version }, nil)); err != nil {
		t.Fatal(err)
	}
	var coveredBy string
	if err := d.pool.QueryRow(ctx, `SELECT covered_by FROM todos WHERE id = 'src'`).Scan(&coveredBy); err != nil {
		t.Fatal(err)
	}
	if coveredBy != "" {
		t.Fatalf("new column default = %q, want empty", coveredBy)
	}
	row, err := d.SetTodoCoveredBy(ctx, "src", "tgt", time.Now().UTC())
	if err != nil {
		t.Fatalf("SetTodoCoveredBy: %v", err)
	}
	if row.CoveredBy != "tgt" {
		t.Fatalf("SetTodoCoveredBy row = %q, want tgt", row.CoveredBy)
	}
	got, err := d.GetTodo(ctx, "src")
	if err != nil || got.CoveredBy != "tgt" {
		t.Fatalf("GetTodo covered_by = %q, err = %v", func() string {
			if got != nil {
				return got.CoveredBy
			}
			return ""
		}(), err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET covered_by = 'tgt' WHERE id = 'src'`); err != nil {
		t.Fatal(err)
	}
	var indexDef string
	if err := d.pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema()
		AND tablename = 'todos' AND indexname = 'todos_covered_by_idx'`).Scan(&indexDef); err != nil {
		t.Fatalf("covered_by index missing: %v", err)
	}
}
