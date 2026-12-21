package appointments

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/todo/statestore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
)

func TestAppointmentPreviousWriter(t *testing.T) {
	database := callDatabase(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "slot", InstalledAt: now.Add(-time.Hour)}
	ctx := scopedCaller(t, database, owner, extension.ScopeAppointmentsCall)
	takeover := func(holder string) *db.ManagerWriterLease {
		t.Helper()
		lease, err := database.TakeoverManagerWriterLease(ctx, holder, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return lease
	}
	database.SetWriterLease(takeover("current"))
	due, moved, separate := now.Add(-time.Minute), now.Add(-2*time.Minute), now.Add(time.Hour)
	create := func(ref wire.AppointmentRef) db.TodoAppointment {
		t.Helper()
		approvedOccurrence(t, database, ctx, ref, due)
		row, err := database.Appointment(ctx, owner, ref)
		if err != nil || row.TodoID == "" || row.UpdatedAt.IsZero() {
			t.Fatalf("missing Phase A projection: %+v %v", row, err)
		}
		return row
	}
	move, finish, remove, unknown := create("move"), create("finish"), create("remove"), create("unknown")
	standalone := db.TodoAppointment{Owner: owner, Ref: "separate", Binding: "independent", Approval: "approved",
		Title: "Standalone", DueAt: &separate, UpdatedAt: now}
	if err := database.Transaction(ctx, func(tx pgx.Tx) error {
		return db.CreateAppointmentTx(ctx, tx, standalone)
	}); err != nil {
		t.Fatal(err)
	}

	// Give one existing booking the pre-marker shape before the old writer takes over.
	var unmarked string
	if err := database.QueryRow(ctx, `UPDATE todo_appointments SET projected_todo_id=NULL
		WHERE binding=$1 RETURNING todo_id`, unknown.Binding).Scan(&unmarked); err != nil {
		t.Fatal(err)
	}
	// Simulate v0.17.0 (e4a55cdc24). Its edits touch only todos. The original
	// foreign key clears todo_id on delete. Use a clock behind the new writer.
	takeover("previous")
	exec := func(query string, args ...any) {
		t.Helper()
		var id string
		if err := database.QueryRow(ctx, query+" RETURNING id", args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
	}
	older := now.Add(-time.Hour)
	exec(`UPDATE todos SET title='Rescheduled', due_at=$2, updated_at=$3 WHERE id=$1`, move.TodoID, moved, older)
	exec(`UPDATE todos SET done_at=$2, updated_at=$2 WHERE id=$1`, finish.TodoID, older)
	exec(`DELETE FROM todos WHERE id=$1`, remove.TodoID)
	exec(`DELETE FROM todos WHERE id=$1`, unmarked)
	if _, err := database.Appointment(ctx, owner, move.Ref); !errors.Is(err, db.ErrWriterLeaseLost) {
		t.Fatalf("superseded Manager attempted repair: %v", err)
	}
	database.SetWriterLease(takeover("returning"))
	stale := db.WithAppointmentScope(ctx, db.AppointmentRevisionOf(ctx), extension.ScopeAppointmentsCall, "retired", true)
	if _, err := database.Appointment(stale, owner, move.Ref); !errors.Is(err, db.ErrAppointmentDenied) {
		t.Fatalf("retired installation attempted repair: %v", err)
	}
	// A different booking may query this window before any of these rows is read.
	times, err := database.AppointmentConflicts(ctx, "", now.Add(-time.Hour), separate.Add(time.Hour))
	if err != nil || len(times) != 2 || !times[0].Equal(moved) || !times[1].Equal(separate) {
		t.Fatalf("unreconciled conflicts: %v %v", times, err)
	}
	phone := &testPhone{database: database, onRing: func(context.Context, assistantwire.CallRing) assistantwire.CallRingResult {
		return assistantwire.CallRingResult{Devices: 1}
	}}
	host := &callHost{phone: phone}
	ring := func(row db.TodoAppointment, at time.Time) (any, error) {
		return callRequest(ctx, host, "appointments.ring", wire.AppointmentRingParams{Mode: wire.AppointmentRingModeAutomatic,
			Occurrence: wire.AppointmentOccurrence{ExternalRef: row.Ref, Binding: row.Binding, ExpectedDueAt: at}})
	}
	for _, stale := range []db.TodoAppointment{move, finish, remove, unknown} {
		if _, err := ring(stale, due); !errors.Is(err, changed) {
			t.Fatalf("%s: stale automatic call: %v", stale.Ref, err)
		}
	}
	read := func(before db.TodoAppointment) db.TodoAppointment {
		t.Helper()
		got, err := database.Appointment(ctx, owner, before.Ref)
		if err != nil || got.Binding != before.Binding || got.Approval != before.Approval {
			t.Fatalf("%s lost identity: %+v %v", before.Ref, got, err)
		}
		return got
	}
	if got := read(move); got.Title != "Rescheduled" || got.DueAt == nil || !got.DueAt.Equal(moved) || !got.UpdatedAt.Equal(older) {
		t.Fatalf("move: %+v", got)
	}
	if got := read(finish); !got.Done || got.TodoID != finish.TodoID {
		t.Fatalf("completion: %+v", got)
	}
	for _, lost := range []db.TodoAppointment{remove, unknown} {
		if got := read(lost); got.DueAt != nil || got.Done || got.TodoID != "" {
			t.Fatalf("lost projection still active: %+v", got)
		}
	}
	if got := read(standalone); got.DueAt == nil || !got.DueAt.Equal(separate) || got.TodoID != "" {
		t.Fatalf("standalone: %+v", got)
	}
	var valid bool
	err = database.QueryRow(ctx, `SELECT
		EXISTS(SELECT FROM todo_appointments WHERE binding=$1 AND todo_id IS NULL AND projected_todo_id=$2 AND due_at IS NULL)
		AND EXISTS(SELECT FROM todo_appointments WHERE binding=$3 AND todo_id IS NULL AND projected_todo_id IS NULL AND due_at=$4)
		AND NOT EXISTS(SELECT FROM appointment_call_receipts)`, remove.Binding, remove.TodoID, unknown.Binding, due).Scan(&valid)
	if err != nil || !valid || phone.rings.Load() != 0 {
		t.Fatalf("lost orphan evidence or admitted a stale call: %v %v", valid, err)
	}
	first, err := ring(move, moved)
	if err != nil || first.(wire.AppointmentRingResult).Receipt == "" {
		t.Fatalf("rescheduled call: %+v %v", first, err)
	}
	if replay, err := ring(move, moved); err != nil || replay != first || phone.rings.Load() != 1 {
		t.Fatalf("rescheduled call replay: %+v %v", replay, err)
	}
}

func TestAppointmentReconcileWaitsForOwnerEdit(t *testing.T) {
	database := callDatabase(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "slot", InstalledAt: now.Add(-time.Hour)}
	ctx, cancel := context.WithTimeout(scopedCaller(t, database, owner, extension.ScopeAppointmentsManage), 10*time.Second)
	defer cancel()
	target := approvedOccurrence(t, database, ctx, "visit", now.Add(time.Hour))
	var id string
	if err := database.QueryRow(ctx, `UPDATE todos SET due_at=$1, updated_at=$2 RETURNING id`, now, now).Scan(&id); err != nil {
		t.Fatal(err)
	}
	final := now.Add(2 * time.Hour)
	result := make(chan error, 1)
	err := database.Transaction(ctx, func(tx pgx.Tx) error {
		if _, err := db.EditTodoTx(ctx, tx, id, db.TodoEdit{SetDue: true, DueAt: &final}, now.Add(time.Second), statestore.Machine{}); err != nil {
			return err
		}
		go func() {
			got, err := database.Appointment(ctx, owner, target.ExternalRef)
			if err == nil && (got.DueAt == nil || !got.DueAt.Equal(final)) {
				err = errors.New("repair overwrote a concurrent owner edit")
			}
			result <- err
		}()
		_, err := waitBlocked(ctx, database, tx.Conn().PgConn().PID(), "%todo_appointments%")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestAppointmentUnverifiedProjection(t *testing.T) {
	database := callDatabase(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "slot", InstalledAt: now.Add(-time.Hour)}
	ctx := scopedCaller(t, database, owner, extension.ScopeAppointmentsCall)
	target := approvedOccurrence(t, database, ctx, "visit", now.Add(-time.Minute))
	host := &callHost{phone: &testPhone{database: database}}
	for _, expected := range []string{"", "another-reminder"} {
		// A pre-marker pair with conflicting values at the same revision, then a
		// known projection pointing at the wrong reminder. Neither can be adopted.
		var title string
		err := database.QueryRow(ctx, `UPDATE todo_appointments SET projected_todo_id=NULLIF($1,''), title='Original'
			WHERE binding=$2 RETURNING title`, expected, target.Binding).Scan(&title)
		if err != nil {
			t.Fatal(err)
		}
		request := wire.AppointmentRingParams{Occurrence: target, Mode: wire.AppointmentRingModeAutomatic}
		if _, err := callRequest(ctx, host, "appointments.ring", request); !errors.Is(err, changed) {
			t.Fatalf("unverified projection admitted: %v", err)
		}
		row, err := database.Appointment(ctx, owner, target.ExternalRef)
		if err != nil || row.Title != title || host.phone.rings.Load() != 0 {
			t.Fatalf("unverified reminder changed the booking: %+v %v", row, err)
		}
	}
}
