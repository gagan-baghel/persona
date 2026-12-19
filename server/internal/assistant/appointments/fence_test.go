package appointments

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

func (host *callHost) Insert(ctx context.Context, row db.TodoRow) error {
	return host.phone.database.CreateTodo(ctx, row)
}

func (host *callHost) Change(ctx context.Context, row db.TodoAppointment, edit *db.TodoEdit) error {
	ctx = db.WithAppointmentGuard(ctx, row)
	if edit == nil {
		return host.phone.database.DeleteTodo(ctx, row.TodoID)
	}
	_, err := host.phone.database.EditTodo(ctx, row.TodoID, *edit, time.Now().UTC())
	return err
}

func scopedCaller(test *testing.T, database *db.DB, owner assistantwire.AppointmentInstallation, grant string) context.Context {
	test.Helper()
	ctx := test.Context()
	record := extension.Record{ID: string(owner.Extension), StorageID: string(owner.StorageID), Version: "1.0.0", Enabled: true,
		Manifest: json.RawMessage(`{}`), InstalledAt: owner.InstalledAt, UpdatedAt: owner.InstalledAt, Source: extension.SourceInstalled,
		Granted: extension.Permissions{Hub: []string{grant}, Storage: &extension.StoragePermission{Keys: []string{"meeting"}}}}
	if err := database.PutExtension(ctx, record); err != nil {
		test.Fatal(err)
	}
	run := rand.Text()
	err := database.Transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO extension_storage_spaces(id,plugin,extension_key,installed_at,runtime,state)
			VALUES($1,$2,$3,$4,$5,'{}')`, rand.Text(), owner.StorageID, owner.Extension, owner.InstalledAt, run)
		return err
	})
	if err != nil {
		test.Fatal(err)
	}
	revision := db.AppointmentRevision{Owner: owner, UpdatedAt: record.UpdatedAt, Version: record.Version, Source: record.Source, TrustedBuiltin: owner.Extension == "weekly-review"}
	ctx = db.WithAppointmentScope(ctx, revision, grant, run, true)
	return assistantwire.WithAppointmentCaller(ctx, owner, func() bool { return true })
}

func waitBlocked(ctx context.Context, database *db.DB, blocker uint32, query string) (uint32, error) {
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		var waiter uint32
		err := database.QueryRow(ctx, `SELECT pid FROM pg_stat_activity WHERE datname=current_database()
			AND $1=ANY(pg_blocking_pids(pid)) AND query LIKE $2`, blocker, query).Scan(&waiter)
		if !errors.Is(err, pgx.ErrNoRows) {
			return waiter, err
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-tick.C:
		}
	}
}

func approveMove(test *testing.T, ctx context.Context, database *db.DB, row db.TodoAppointment, target, expires time.Time) wire.AppointmentBookParams {
	test.Helper()
	move := wire.AppointmentBookParams{ExternalRef: row.Ref, Binding: row.Binding, ExpectedDueAt: row.DueAt.UTC(), DueAt: target}
	input, err := json.Marshal(proposal{Owner: row.Owner, Request: move, UpdatedAt: row.UpdatedAt.UTC()})
	if err != nil {
		test.Fatal(err)
	}
	card := proto.Interaction{ID: CardPrefix + rand.Text(), ToolInput: input, CreatedAt: time.Now().UTC(), ExpiresAt: expires}
	if err := database.InsertInteraction(ctx, card); err != nil {
		test.Fatal(err)
	}
	allow := true
	if err := database.FinishInteraction(ctx, card.ID, "resolved", &proto.Resolution{Allow: &allow}); err != nil {
		test.Fatal(err)
	}
	move.ApprovalID = wire.AppointmentApprovalID(card.ID)
	return move
}

func TestAppointmentUninstallInterleaving(test *testing.T) {
	test.Run("linked", func(test *testing.T) { checkAppointmentUninstall(test, false) })
	test.Run("detached", func(test *testing.T) { checkAppointmentUninstall(test, true) })
}

func checkAppointmentUninstall(test *testing.T, detached bool) {
	for _, method := range []string{"appointments.ring", "appointments.book", "appointments.finish", "appointments.cancel"} {
		test.Run(method, func(test *testing.T) {
			database := callDatabase(test)
			now := time.Now().UTC().Truncate(time.Microsecond)
			owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "slot", InstalledAt: now.Add(-time.Hour)}
			grant := extension.ScopeAppointmentsManage
			if method == "appointments.ring" {
				grant = extension.ScopeAppointmentsCall
			}
			ctx, cancel := context.WithTimeout(scopedCaller(test, database, owner, grant), 15*time.Second)
			defer cancel()
			var registry sync.Mutex
			ctx = assistantwire.WithAppointmentCaller(ctx, owner, func() bool {
				registry.Lock()
				defer registry.Unlock()
				return true
			})
			target := approvedOccurrence(test, database, ctx, "planning", now.Add(-time.Minute))
			row, err := database.Appointment(ctx, owner, target.ExternalRef)
			if err != nil {
				test.Fatal(err)
			}
			lock, key, waiting := `SELECT 1 FROM todos WHERE id=$1 FOR UPDATE`, row.TodoID, "%todos%"
			if detached {
				var id string
				if err := database.QueryRow(ctx, `UPDATE todo_appointments SET todo_id=NULL, projected_todo_id='' WHERE todo_id=$1 RETURNING binding`, row.TodoID).Scan(&id); err != nil {
					test.Fatal(err)
				}
				if err := database.DeleteTodo(ctx, row.TodoID); err != nil {
					test.Fatal(err)
				}
				lock, key, waiting = `SELECT 1 FROM todo_appointments WHERE binding=$1 FOR UPDATE`, id, "%todo_appointments%"
			}
			host := &callHost{phone: &testPhone{database: database, onRing: func(context.Context, assistantwire.CallRing) assistantwire.CallRingResult {
				return assistantwire.CallRingResult{Devices: 1}
			}}}
			var params any = target
			switch method {
			case "appointments.ring":
				params = wire.AppointmentRingParams{Mode: wire.AppointmentRingModeAutomatic, Occurrence: target}
			case "appointments.book":
				params = approveMove(test, ctx, database, row, now.Add(time.Hour), now.Add(time.Minute))
			}
			result, retired := make(chan error, 1), make(chan error, 1)
			err = database.Transaction(ctx, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, lock, key); err != nil {
					return err
				}
				go func() { _, err := callRequest(ctx, host, method, params); result <- err }()
				writer, err := waitBlocked(ctx, database, tx.Conn().PgConn().PID(), waiting)
				if err != nil {
					return err
				}
				go func() {
					registry.Lock()
					defer registry.Unlock()
					retired <- database.DeleteExtensionRecordRetainingData(ctx, extension.Record{ID: string(owner.Extension), StorageID: string(owner.StorageID),
						InstalledAt: owner.InstalledAt, Version: "1.0.0", Source: extension.SourceInstalled}, false)
				}()
				_, err = waitBlocked(ctx, database, writer, "SELECT 1 FROM plugins%FOR UPDATE")
				return err
			})
			if err != nil {
				test.Fatal(err)
			}
			if err := errors.Join(<-result, <-retired); err != nil {
				test.Fatal(err)
			}
			var count int
			if err := database.QueryRow(ctx, `SELECT (SELECT count(*) FROM todo_appointments)+(SELECT count(*) FROM appointment_call_receipts)`).Scan(&count); err != nil || count != 0 {
				test.Fatalf("uninstall left %d appointments or receipts: %v", count, err)
			}
			if method == "appointments.ring" && host.phone.rings.Load() != 1 {
				test.Fatal("the admitted call did not ring exactly once")
			}
		})
	}
}

func TestAppointmentCreateFence(test *testing.T) {
	database := callDatabase(test)
	now := time.Now().UTC().Truncate(time.Microsecond)
	owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "slot", InstalledAt: now.Add(-time.Hour)}
	ctx, cancel := context.WithTimeout(scopedCaller(test, database, owner, extension.ScopeAppointmentsManage), 10*time.Second)
	defer cancel()
	meeting := PersonalTodo("Planning", "", now.Add(time.Hour))
	meeting.Appointment = &db.TodoAppointment{Owner: owner, Ref: "visit", Binding: "binding", Approval: "approved"}
	result := make(chan error, 1)
	err := database.Transaction(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE plugins SET enabled=false WHERE id=$1`, owner.StorageID); err != nil {
			return err
		}
		plain := PersonalTodo("Errand", "", now.Add(time.Hour))
		if err := database.CreateTodo(ctx, plain); err != nil {
			return err
		}
		if _, err := database.EditTodo(ctx, plain.ID, db.TodoEdit{SetDue: true}, now); err != nil {
			return err
		}
		if err := database.DeleteTodo(ctx, plain.ID); err != nil {
			return err
		}
		go func() { result <- database.CreateTodo(ctx, meeting) }()
		_, err := waitBlocked(ctx, database, tx.Conn().PgConn().PID(), "%plugins%")
		return err
	})
	if err != nil {
		test.Fatal(err)
	}
	if err := <-result; !errors.Is(err, db.ErrAppointmentDenied) {
		test.Fatalf("disabled booking: %v", err)
	}
	if rows, err := database.ListTodos(ctx); err != nil || len(rows) != 0 {
		test.Fatalf("unexpected to-dos: %+v %v", rows, err)
	}
}

func TestBookingExpiresWhileWaiting(test *testing.T) {
	for _, boundary := range []string{"approval", "due"} {
		test.Run(boundary, func(test *testing.T) {
			database := callDatabase(test)
			now := time.Now().UTC().Truncate(time.Microsecond)
			owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "slot", InstalledAt: now.Add(-time.Hour)}
			ctx, cancel := context.WithTimeout(scopedCaller(test, database, owner, extension.ScopeAppointmentsManage), 10*time.Second)
			defer cancel()
			old := approvedOccurrence(test, database, ctx, "visit", now.Add(time.Hour))
			row, err := database.Appointment(ctx, owner, old.ExternalRef)
			if err != nil {
				test.Fatal(err)
			}
			deadline := time.Now().UTC().Truncate(time.Microsecond).Add(time.Second)
			due, expires := now.Add(2*time.Hour), deadline
			if boundary == "due" {
				due, expires = deadline, now.Add(time.Hour)
			}
			move := approveMove(test, ctx, database, row, due, expires)
			host := &callHost{phone: &testPhone{database: database}}
			result := make(chan error, 1)
			err = database.Transaction(ctx, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, `SELECT 1 FROM todos WHERE id=$1 FOR UPDATE`, row.TodoID); err != nil {
					return err
				}
				go func() { _, err := callRequest(ctx, host, "appointments.book", move); result <- err }()
				if _, err := waitBlocked(ctx, database, tx.Conn().PgConn().PID(), "%"); err != nil {
					return err
				}
				<-time.After(time.Until(deadline))
				return nil
			})
			if err != nil {
				test.Fatal(err)
			}
			if err := <-result; !errors.Is(err, denied) {
				test.Fatalf("late move: %v", err)
			}
			if current, err := database.Appointment(ctx, owner, row.Ref); err != nil || !current.DueAt.Equal(*row.DueAt) {
				test.Fatalf("late change: %+v %v", current, err)
			}
		})
	}
}

func TestAppointmentRetirementWinsInstallationLock(test *testing.T) {
	for _, method := range []string{"appointments.ring", "appointments.book"} {
		test.Run(method, func(test *testing.T) { checkRetirement(test, method) })
	}
}

func checkRetirement(test *testing.T, method string) {
	grant := extension.ScopeAppointmentsCall
	if method == "appointments.book" {
		grant = extension.ScopeAppointmentsManage
	}
	for _, change := range []struct{ name, query string }{
		{"disable", `UPDATE plugins SET enabled=false`},
		{"revoke", `UPDATE plugins SET granted='{}'`},
		{"replace", `UPDATE plugins SET version='2.0.0'`},
		{"handoff", `UPDATE plugins SET builtin_predecessor=true`},
		{"rename", `UPDATE plugins SET public_id='replacement'`},
		{"revision", `UPDATE plugins SET updated_at=updated_at+interval '1 microsecond'`},
		{"runtime", `UPDATE extension_storage_spaces SET runtime='replacement'`},
		{"uninstall", `DELETE FROM plugins`},
	} {
		test.Run(change.name, func(test *testing.T) {
			database := callDatabase(test)
			now := time.Now().UTC().Truncate(time.Microsecond)
			owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "slot", InstalledAt: now.Add(-time.Hour)}
			ctx, cancel := context.WithTimeout(scopedCaller(test, database, owner, grant), 10*time.Second)
			defer cancel()
			host := &callHost{phone: &testPhone{database: database}}
			target := approvedOccurrence(test, database, ctx, "visit", now.Add(-time.Minute))
			var request any = wire.AppointmentRingParams{Mode: wire.AppointmentRingModeAutomatic, Occurrence: target}
			if method == "appointments.book" {
				row, err := database.Appointment(ctx, owner, target.ExternalRef)
				if err != nil {
					test.Fatal(err)
				}
				request = approveMove(test, ctx, database, row, now.Add(time.Hour), now.Add(time.Minute))
			}
			result := make(chan error, 1)
			err := database.Transaction(ctx, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, `SELECT 1 FROM plugins WHERE id=$1 FOR UPDATE`, owner.StorageID); err != nil {
					return err
				}
				go func() { _, err := callRequest(ctx, host, method, request); result <- err }()
				if _, err := waitBlocked(ctx, database, tx.Conn().PgConn().PID(), "%plugins%"); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, change.query)
				return err
			})
			if err != nil {
				test.Fatal(err)
			}
			if err := <-result; !errors.Is(err, denied) {
				test.Fatalf("retired operation: %v", err)
			}
			if row, err := database.Appointment(ctx, owner, target.ExternalRef); err != nil || row.DueAt == nil || !row.DueAt.Equal(target.ExpectedDueAt) {
				test.Fatalf("retired operation moved the booking: %+v %v", row, err)
			}
			var count int
			if err := database.QueryRow(ctx, `SELECT (SELECT count(*) FROM appointment_call_receipts) + (SELECT count(*) FROM urgent_calls)`).Scan(&count); err != nil || count != 0 {
				test.Fatalf("admitted calls or receipts: %d %v", count, err)
			}
		})
	}
}

func TestOwnerIntentScopeAndReplay(test *testing.T) {
	database := callDatabase(test)
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := database.CreateTodo(test.Context(), PersonalTodo("Existing reminder", "", now.Add(24*time.Hour))); err != nil {
		test.Fatal(err)
	}
	settings.SeedModuleSwitch(test.Context(), database, db.ModuleSwitch{}, true, false, test.Logf)
	owner := assistantwire.AppointmentInstallation{Extension: "weekly-review", StorageID: "weekly-review", InstalledAt: now.Add(-time.Hour)}
	ctx := scopedCaller(test, database, owner, extension.ScopeAppointmentsManage)
	revision := db.AppointmentRevisionOf(ctx)
	host := &callHost{phone: &testPhone{database: database}}
	request := wire.AppointmentBookParams{ExternalRef: "opaque", Title: "Planning", DueAt: now.Add(time.Hour)}
	row := db.TodoAppointment{Owner: owner, Ref: request.ExternalRef}
	mint := func() wire.AppointmentBookParams {
		test.Helper()
		id, revoke, err := AuthorizeOwner(revision, row, &request, nil)
		if err != nil {
			test.Fatal(err)
		}
		test.Cleanup(revoke)
		input := request
		input.ApprovalID = id
		return input
	}
	refuse := func(ctx context.Context, input wire.AppointmentBookParams) {
		test.Helper()
		if _, err := callRequest(ctx, host, "appointments.book", input); !errors.Is(err, denied) {
			test.Fatalf("accepted invalid intent: %v", err)
		}
	}
	forged := request
	forged.ApprovalID = intentPrefix + "fake"
	refuse(ctx, forged)
	changed := mint()
	changed.DueAt = changed.DueAt.Add(time.Minute)
	refuse(ctx, changed)
	changed = mint()
	changed.Title = "Different"
	refuse(ctx, changed)
	foreign := revision
	foreign.Owner.StorageID = "other"
	other := db.WithAppointmentScope(ctx, foreign, extension.ScopeAppointmentsManage, "other", true)
	refuse(assistantwire.WithAppointmentCaller(other, foreign.Owner, func() bool { return true }), mint())
	updated := revision
	updated.Version = "next"
	refuse(db.WithAppointmentScope(ctx, updated, extension.ScopeAppointmentsManage, "other", true), mint())
	autonomous, err := callRequest(ctx, host, "appointments.book", request)
	if err != nil || autonomous.(wire.AppointmentBooking).State != wire.AppointmentStatePending {
		test.Fatalf("autonomous request: %+v %v", autonomous, err)
	}
	approved := mint()
	booked, err := callRequest(ctx, host, "appointments.book", approved)
	if err != nil || booked.(wire.AppointmentBooking).State != wire.AppointmentStateBooked {
		test.Fatalf("owner request: %+v %v", booked, err)
	}
	refuse(ctx, approved)
	current, err := database.Appointment(ctx, owner, row.Ref)
	if err != nil || current.TodoID == "" {
		test.Fatalf("missing reminder after module seed: %+v %v", current, err)
	}
	if err := database.DeleteTodo(ctx, current.TodoID); err != nil {
		test.Fatal(err)
	}
	refuse(ctx, approved)
}

func TestCardReplayCannotRestoreDeletedWeek(test *testing.T) {
	database := callDatabase(test)
	now := time.Now().UTC().Truncate(time.Microsecond)
	owner := assistantwire.AppointmentInstallation{Extension: "weekly-review", StorageID: "weekly-review", InstalledAt: now.Add(-time.Hour)}
	ctx := scopedCaller(test, database, owner, extension.ScopeAppointmentsManage)
	host := &callHost{phone: &testPhone{database: database}}
	book := func(ref wire.AppointmentRef) (wire.AppointmentBookParams, db.TodoAppointment) {
		test.Helper()
		input := wire.AppointmentBookParams{ExternalRef: ref, DueAt: now.Add(time.Hour), Title: "Review"}
		pending, err := callRequest(ctx, host, "appointments.book", input)
		if err != nil {
			test.Fatal(err)
		}
		input.ApprovalID = pending.(wire.AppointmentBooking).ApprovalID
		allow := true
		if err := database.FinishInteraction(ctx, string(input.ApprovalID), "resolved", &proto.Resolution{Allow: &allow}); err != nil {
			test.Fatal(err)
		}
		if _, err := callRequest(ctx, host, "appointments.book", input); err != nil {
			test.Fatal(err)
		}
		row, err := database.Appointment(ctx, owner, ref)
		if err != nil || row.TodoID == "" {
			test.Fatalf("missing booking: %+v %v", row, err)
		}
		return input, row
	}
	old, first := book("2026-W49")
	if err := database.DeleteTodo(ctx, first.TodoID); err != nil {
		test.Fatal(err)
	}
	_, second := book(wire.AppointmentRef(rand.Text()))
	if _, err := callRequest(ctx, host, "appointments.book", old); !errors.Is(err, changed) {
		test.Fatalf("old card restored a deleted occurrence: %v", err)
	}
	tombstone, err := database.Appointment(ctx, owner, old.ExternalRef)
	if err != nil || tombstone.Binding != first.Binding || tombstone.TodoID != "" || second.Binding == first.Binding {
		test.Fatalf("lost cancellation: %+v %v", tombstone, err)
	}
}

func TestManualIntentRejectsAlterationAndReceiptReplay(test *testing.T) {
	database := callDatabase(test)
	now := time.Now().UTC().Truncate(time.Microsecond)
	owner := assistantwire.AppointmentInstallation{Extension: "weekly-review", StorageID: "weekly-review", InstalledAt: now.Add(-time.Hour)}
	ctx := scopedCaller(test, database, owner, extension.ScopeAppointmentsCall)
	host := &callHost{phone: &testPhone{database: database, onRing: func(context.Context, assistantwire.CallRing) assistantwire.CallRingResult {
		return assistantwire.CallRingResult{Devices: 1}
	}}}
	request := wire.AppointmentRingParams{Mode: wire.AppointmentRingModeManual, Brief: "Planning",
		Occurrence: approvedOccurrence(test, database, ctx, "opaque", now.Add(time.Hour))}
	request.Occurrence.NavigationRef = "2026-W49"
	row, err := database.Appointment(ctx, owner, request.Occurrence.ExternalRef)
	if err != nil {
		test.Fatal(err)
	}
	mint := func() wire.AppointmentRingParams {
		test.Helper()
		id, revoke, err := AuthorizeOwner(db.AppointmentRevisionOf(ctx), row, nil, &request)
		if err != nil {
			test.Fatal(err)
		}
		test.Cleanup(revoke)
		input := request
		input.ApprovalID = id
		return input
	}
	refuse := func(input wire.AppointmentRingParams) {
		test.Helper()
		if _, err := callRequest(ctx, host, "appointments.ring", input); !errors.Is(err, denied) {
			test.Fatalf("accepted invalid manual intent: %v", err)
		}
	}
	altered := mint()
	altered.Brief = "Different"
	refuse(altered)
	altered = mint()
	altered.Occurrence.NavigationRef = "2026-W50"
	refuse(altered)
	expired := mint()
	value, _ := intents.Load(expired.ApprovalID)
	intent := value.(ownerIntent)
	intent.expires = now
	intents.Store(expired.ApprovalID, intent)
	refuse(expired)
	valid := mint()
	result, err := callRequest(ctx, host, "appointments.ring", valid)
	if err != nil || result.(wire.AppointmentRingResult).Outcome != wire.AppointmentRingOutcomeAccepted {
		test.Fatalf("direct call: %+v %v", result, err)
	}
	refuse(valid)
	if host.phone.rings.Load() != 1 || host.starts.Load() != 1 {
		test.Fatal("manual authorization did not ring exactly once")
	}
}
