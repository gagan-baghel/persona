package db

import (
	"bytes"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestMigrateTaskLinks(t *testing.T) {
	files, err := fs.Glob(migrations, "migrations/manager/*_task_links.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("task_links manager migration: files = %v, err = %v", files, err)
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
	if _, err := d.pool.Exec(ctx, `INSERT INTO todos (id, title) VALUES ('existing-task', 'Existing task')`); err != nil {
		t.Fatal(err)
	}
	const readTodo = `SELECT to_jsonb(todos) FROM todos WHERE id = 'existing-task'`
	var before, after []byte
	if err := d.pool.QueryRow(ctx, readTodo).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v <= version }, nil)); err != nil {
		t.Fatal(err)
	}
	if err := d.pool.QueryRow(ctx, readTodo).Scan(&after); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("existing task changed after upgrade: before = %s, after = %s, err = %v", before, after, err)
	}

	var defaults []string
	var emptyMetadata bool
	err = d.pool.QueryRow(ctx, `INSERT INTO task_links (id, task_id, kind, external_ref, created_at, updated_at)
		VALUES ('link', 'existing-task', 'artifact', 'result', now(), now())
		RETURNING ARRAY[source_extension, role, delivery_state, label, url], meta_json = '{}'::jsonb`).Scan(&defaults, &emptyMetadata)
	if err != nil || !slices.Equal(defaults, []string{"", "reference", "", "", ""}) || !emptyMetadata {
		t.Fatalf("task link defaults: values = %q, empty metadata = %v, err = %v", defaults, emptyMetadata, err)
	}

	for _, tc := range []struct {
		name                                                         string
		id, taskID, kind, externalRef, role, deliveryState, sqlState string
	}{
		{"duplicate ID", "link", "existing-task", "artifact", "other-result", "reference", "", "23505"},
		{"duplicate association", "other-link", "existing-task", "artifact", "result", "delivery", "", "23505"},
		{"missing task", "other-link", "missing-task", "artifact", "other-result", "reference", "", "23503"},
		{"empty kind", "other-link", "existing-task", "", "other-result", "reference", "", "23514"},
		{"invalid role", "other-link", "existing-task", "artifact", "other-result", "other", "", "23514"},
		{"reference with delivery state", "other-link", "existing-task", "artifact", "other-result", "reference", "accepted", "23514"},
		{"context with delivery state", "other-link", "existing-task", "artifact", "other-result", "context", "accepted", "23514"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := d.pool.Exec(t.Context(), `INSERT INTO task_links (id, task_id, kind, external_ref, role, delivery_state, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, now(), now())`, tc.id, tc.taskID, tc.kind, tc.externalRef, tc.role, tc.deliveryState)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tc.sqlState {
				t.Fatalf("insert error = %v, want SQLSTATE %s", err, tc.sqlState)
			}
		})
	}
	var index string
	err = d.pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema()
		AND tablename = 'task_links' AND indexname = 'idx_task_links_reverse'`).Scan(&index)
	if err != nil || !strings.HasSuffix(index, " USING btree (kind, external_ref)") {
		t.Fatalf("reverse index = %q, err = %v", index, err)
	}
}

func TestMigrateTaskLinksLifecycle(t *testing.T) {
	files, err := fs.Glob(migrations, "migrations/manager/*_task_links_lifecycle.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("task_links_lifecycle manager migration: files = %v, err = %v", files, err)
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
	if _, err := d.pool.Exec(ctx, `INSERT INTO todos (id, title) VALUES ('existing-task', 'Existing task')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO task_links (id, task_id, kind, external_ref, created_at, updated_at)
		VALUES ('pre-existing', 'existing-task', 'inbox_item', 'inbox:item-pre', now(), now())`); err != nil {
		t.Fatal(err)
	}
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v <= version }, nil)); err != nil {
		t.Fatal(err)
	}

	// Pre-existing rows default to confirmed/manual with NULL rejected_at.
	var state, sourceKind, confidence string
	var rejectedNull bool
	if err := d.pool.QueryRow(ctx, `SELECT state, source_kind, confidence, rejected_at IS NULL
		FROM task_links WHERE id = 'pre-existing'`).Scan(&state, &sourceKind, &confidence, &rejectedNull); err != nil {
		t.Fatal(err)
	}
	if state != TaskLinkStateConfirmed || sourceKind != TaskLinkSourceManual || confidence != "" || !rejectedNull {
		t.Fatalf("migrated row defaults = (%q, %q, %q, rejected_null=%v)", state, sourceKind, confidence, rejectedNull)
	}

	// N-1 binaries omitting new columns continue to insert cleanly with safe defaults.
	if err := d.pool.QueryRow(ctx, `INSERT INTO task_links (id, task_id, kind, external_ref, created_at, updated_at)
		VALUES ('n-minus-1', 'existing-task', 'artifact', 'ref-1', now(), now())
		RETURNING state, source_kind, confidence, rejected_at IS NULL`).Scan(&state, &sourceKind, &confidence, &rejectedNull); err != nil {
		t.Fatal(err)
	}
	if state != TaskLinkStateConfirmed || sourceKind != TaskLinkSourceManual || confidence != "" || !rejectedNull {
		t.Fatalf("N-1 insert defaults = (%q, %q, %q, rejected_null=%v)", state, sourceKind, confidence, rejectedNull)
	}

	// CHECK constraints reject invalid enum values and state/rejected_at mismatches.
	for _, tc := range []struct {
		name, id, ref, state, sourceKind, confidence string
		hasRejectedAt                                bool
	}{
		{"invalid state", "bad-1", "r1", "pending", "manual", "", false},
		{"invalid source_kind", "bad-2", "r2", "confirmed", "unknown", "", false},
		{"invalid confidence", "bad-3", "r3", "suggested", "judge", "certain", false},
		{"rejected without timestamp", "bad-4", "r4", "rejected", "manual", "", false},
		{"confirmed with timestamp", "bad-5", "r5", "confirmed", "manual", "", true},
		{"suggested with timestamp", "bad-6", "r6", "suggested", "judge", "high", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rejectedExpr any
			if tc.hasRejectedAt {
				rejectedExpr = "2026-12-05T10:00:00Z"
			}
			_, err := d.pool.Exec(t.Context(), `INSERT INTO task_links
				(id, task_id, kind, external_ref, state, source_kind, confidence, rejected_at, created_at, updated_at)
				VALUES ($1, 'existing-task', 'inbox_item', $2, $3, $4, $5, $6::timestamptz, now(), now())`,
				tc.id, tc.ref, tc.state, tc.sourceKind, tc.confidence, rejectedExpr)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
				t.Fatalf("insert error = %v, want SQLSTATE 23514", err)
			}
		})
	}

	for _, idxName := range []string{"idx_task_links_inbox_active", "idx_task_links_inbox_rejected"} {
		var def string
		if err := d.pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema()
			AND tablename = 'task_links' AND indexname = $1`, idxName).Scan(&def); err != nil || !strings.Contains(def, "inbox_item_id") {
			t.Fatalf("partial index %s = %q, err = %v", idxName, def, err)
		}
	}
}
