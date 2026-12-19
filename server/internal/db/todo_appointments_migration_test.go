package db

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestAppointmentStateMigration(t *testing.T) {
	ctx := t.Context()
	database, err := Attach(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if err := database.migrateFrom(ctx, buildOf(t, func(version int64) bool { return version < 20261213094110 }, nil)); err != nil {
		t.Fatal(err)
	}
	exec := func(query string) {
		t.Helper()
		if _, err := database.pool.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO todos(id,title,item_type,origin,due_at,updated_at,done_at,remind_at)
		SELECT id, 'Visit', kind, '', '2026-12-15 09:00Z', '2026-12-10 09:00Z',
			CASE WHEN id='finished' THEN '2026-12-11 09:00Z'::timestamptz END, '2026-12-15 08:30Z'
		FROM (VALUES ('open','personal'), ('finished','personal'), ('task','task'), ('removed','personal')) AS items(id,kind);
		INSERT INTO todo_appointments(installation,installed_at,external_ref,binding,approval_id,todo_id)
		SELECT 'slot','2026-12-01 00:00Z',id,'binding-'||id,'approval-'||id,id FROM todos;
		DELETE FROM todos WHERE id='removed';
		INSERT INTO appointment_call_receipts(binding,due_at,approval_id,outcome)
		VALUES('binding-open','2026-12-15 09:00Z','','quiet')`)
	migration, err := migrations.ReadFile("migrations/manager/20261213094110_appointment_state.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var valid bool
	err = database.QueryRow(ctx, `SELECT count(*)=4 AND bool_and(updated_at IS NOT NULL AND (CASE external_ref
		WHEN 'open' THEN title='Visit' AND due_at='2026-12-15 09:00Z' AND updated_at='2026-12-10 09:00Z' AND done_at IS NULL
		WHEN 'finished' THEN done_at='2026-12-11 09:00Z'
		ELSE due_at IS NULL AND done_at IS NULL END) IS TRUE) FROM todo_appointments`).Scan(&valid)
	if err != nil || !valid {
		t.Fatalf("backfill: %v %v", valid, err)
	}
	exec(`UPDATE todo_appointments SET todo_id=NULL, projected_todo_id='' WHERE external_ref='open';
		INSERT INTO todo_appointments(installation,installed_at,external_ref,binding,approval_id,todo_id)
		VALUES ('slot','2026-12-01 00:00Z','legacy','adopted','approved','open')`)
	owner := assistantwire.AppointmentInstallation{StorageID: "slot", Extension: "sample", InstalledAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	legacy, err := database.Appointment(ctx, owner, "legacy")
	if err != nil || legacy.TodoID != "open" || legacy.DueAt == nil || legacy.Title != "Visit" || legacy.Binding != "adopted" {
		t.Fatalf("legacy insert after upgrade: %+v %v", legacy, err)
	}
	exec(`UPDATE todos SET due_at='2026-12-15 11:00Z' WHERE id='open'`)
	exec(string(migration))
	// Check the frozen SQL directly. A Manager read would now reconcile the edit.
	var stored time.Time
	err = database.QueryRow(ctx, `SELECT due_at FROM todo_appointments WHERE binding='adopted'`).Scan(&stored)
	if err != nil || !stored.Equal(*legacy.DueAt) {
		t.Fatalf("migration replay changed the booking: %v %v", stored, err)
	}
	adopted, err := database.Appointment(ctx, owner, "legacy")
	if err != nil || adopted.DueAt == nil || !adopted.DueAt.Equal(legacy.DueAt.Add(2*time.Hour)) {
		t.Fatalf("missed a legacy edit at the same revision: %+v %v", adopted, err)
	}
	row, err := database.Appointment(ctx, owner, "open")
	if err != nil || row.TodoID != "" || row.Binding != "binding-open" || row.Approval != "approval-open" || row.DueAt == nil || !row.DueAt.Equal(*legacy.DueAt) {
		t.Fatalf("rerun lost the detached appointment: %+v %v", row, err)
	}
	err = database.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM appointment_call_receipts WHERE binding='binding-open' AND outcome='quiet')
		AND EXISTS(SELECT 1 FROM todos WHERE id='open' AND remind_at='2026-12-15 08:30Z')`).Scan(&valid)
	if err != nil || !valid {
		t.Fatalf("lost legacy reminder or receipt: %v %v", valid, err)
	}
}
