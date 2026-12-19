package db

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// notObjects are JSON values the resolved launch column must never hold.
var notObjects = []string{`"claude"`, `[]`, `null`, `1`, `true`}

// PutCustody refuses a resolved launch that is not one JSON object before it reaches the database, for every caller.
func TestPutCustodyRefusesAResolvedLaunchThatIsNotAnObject(t *testing.T) {
	d := &DB{} // never reached: the check comes first
	for _, raw := range append(notObjects, `{"runtime":`, ` `) {
		err := d.PutCustody(context.Background(), CustodyRow{ChildMachine: "box", ChildSession: "child",
			ParentKind: CustodyParentConversation, ParentSession: "main", ResolvedLaunch: json.RawMessage(raw)})
		if err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, raw := range []string{`{}`, ` {"runtime":"claude"}`} {
		if !jsonObject(json.RawMessage(raw)) {
			t.Errorf("%q is an object", raw)
		}
	}
}

// The shape check on assistant_custody.resolved_launch: on a fresh database it keeps the column an object or NULL; added
// over rows that predate it (NOT VALID) it scans none of them, and the writes the launch path makes still succeed.
func TestCustodyResolvedLaunchShapeCheck(t *testing.T) {
	files, err := fs.Glob(migrations, "migrations/manager/*_assistant_custody_resolved_launch_shape.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("migration: %v %v", files, err)
	}
	migration, err := migrations.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	d, err := Open(ctx, migratedDatabase(t, ManagerSet), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	object := json.RawMessage(`{"machine_id":"box","runtime":"claude","capability":"readonly"}`)
	put := func(session string, resolved json.RawMessage) error {
		return d.PutCustody(ctx, CustodyRow{ChildMachine: "box", ChildSession: session, ParentKind: CustodyParentConversation,
			ParentSession: "main", ResolvedLaunch: resolved})
	}
	insertRaw := func(session, raw string) error {
		_, err := d.pool.Exec(ctx, `INSERT INTO assistant_custody (child_machine, child_session, parent_kind, parent_session, resolved_launch)
			VALUES ('box', $1, 'conversation', 'main', $2::jsonb)`, session, raw)
		return err
	}
	isCheckViolation := func(err error) bool {
		var pg *pgconn.PgError
		return errors.As(err, &pg) && pg.Code == "23514" && pg.ConstraintName == "assistant_custody_resolved_launch_shape"
	}

	// A fresh database: what the launch path writes (an object, or no launch) is stored; nothing else is.
	if err := put("launched", object); err != nil {
		t.Fatalf("an object: %v", err)
	}
	if err := put("no-launch", nil); err != nil {
		t.Fatalf("no launch: %v", err)
	}
	if err := put("launched", nil); err != nil {
		t.Fatalf("a transfer that keeps the launch: %v", err)
	}
	if got, err := d.Custody(ctx, "box", "launched"); err != nil || got == nil || string(got.ResolvedLaunch) == "" {
		t.Fatalf("kept launch: %+v %v", got, err)
	}
	if got, err := d.Custody(ctx, "box", "no-launch"); err != nil || got == nil || len(got.ResolvedLaunch) != 0 {
		t.Fatalf("no launch is NULL: %+v %v", got, err)
	}
	for _, raw := range notObjects {
		if err := insertRaw("bad", raw); !isCheckViolation(err) {
			t.Errorf("fresh database stored %s: %v", raw, err)
		}
	}

	// Rows from before the check, one of them holding what no code path writes; then the migration.
	if _, err := d.pool.Exec(ctx, `ALTER TABLE assistant_custody DROP CONSTRAINT assistant_custody_resolved_launch_shape`); err != nil {
		t.Fatal(err)
	}
	for session, raw := range map[string]string{"old-object": string(object), "old-bad": `"claude"`} {
		if err := insertRaw(session, raw); err != nil {
			t.Fatalf("old row %s: %v", session, err)
		}
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO assistant_custody (child_machine, child_session, parent_kind, parent_session)
		VALUES ('box', 'old-null', 'conversation', 'main')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, string(migration)); err != nil {
		t.Fatalf("migration over old rows: %v", err)
	}
	var validated bool
	if err := d.pool.QueryRow(ctx, `SELECT convalidated FROM pg_constraint WHERE conname = 'assistant_custody_resolved_launch_shape'`).Scan(&validated); err != nil || validated {
		t.Fatalf("NOT VALID: validated %v, %v", validated, err)
	}
	// The launch path's writes on old rows: a new launch, a transfer that keeps the launch, a first launch.
	for _, w := range []struct {
		session  string
		resolved json.RawMessage
	}{{"old-object", object}, {"old-object", nil}, {"old-null", nil}, {"old-null", object}, {"old-bad", object}} {
		if err := put(w.session, w.resolved); err != nil {
			t.Errorf("write on %s (launch %t): %v", w.session, w.resolved != nil, err)
		}
	}
	// New rows are checked again.
	if err := insertRaw("bad-after", `[]`); !isCheckViolation(err) {
		t.Errorf("stored [] after the migration: %v", err)
	}
	// Run again (the runner never does; a hand rerun must not fail either).
	if _, err := d.pool.Exec(ctx, string(migration)); err != nil {
		t.Fatalf("rerun: %v", err)
	}
}
