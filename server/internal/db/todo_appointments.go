package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

var ErrAppointmentChanged = errors.New("appointment changed")
var ErrAppointmentDenied = errors.New("appointment caller no longer authorized")

type AppointmentRevision struct {
	Owner              assistantwire.AppointmentInstallation
	Version            string
	Source             string
	BuiltinPredecessor bool
	UpdatedAt          time.Time
	TrustedBuiltin     bool
	FreshOfficial      bool
}

type appointmentScope struct {
	revision AppointmentRevision
	grant    string
	run      string
	storage  bool
}

type appointmentScopeKey struct{}

func WithAppointmentScope(ctx context.Context, revision AppointmentRevision, grant, run string, storage bool) context.Context {
	return context.WithValue(ctx, appointmentScopeKey{}, appointmentScope{revision, grant, run, storage})
}

func AppointmentRevisionOf(ctx context.Context) AppointmentRevision {
	scope, _ := ctx.Value(appointmentScopeKey{}).(appointmentScope)
	return scope.revision
}

func fenceAppointmentTx(ctx context.Context, tx pgx.Tx, owner assistantwire.AppointmentInstallation) error {
	scope, scoped := ctx.Value(appointmentScopeKey{}).(appointmentScope)
	if !scoped {
		return nil
	}
	if scope.revision.Owner != owner || scope.run == "" || scope.revision.UpdatedAt.IsZero() {
		return ErrAppointmentDenied
	}
	var allowed bool
	revision := scope.revision
	err := tx.QueryRow(ctx, `SELECT true FROM plugins WHERE `+extensionRecordMatch+`
		AND updated_at=$7 AND enabled AND (granted->'hub') ? $8 FOR SHARE`,
		owner.StorageID, owner.Extension, revision.Version, owner.InstalledAt, revision.Source, revision.BuiltinPredecessor, revision.UpdatedAt, scope.grant).Scan(&allowed)
	if err == nil && scope.storage {
		err = tx.QueryRow(ctx, `SELECT true FROM extension_storage_spaces WHERE plugin=$1 AND installed_at=$2
			AND NOT retained AND runtime=$3 FOR SHARE`, owner.StorageID, owner.InstalledAt, scope.run).Scan(&allowed)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAppointmentDenied
	}
	return err
}

type TodoAppointment struct {
	Owner     assistantwire.AppointmentInstallation
	Ref       wire.AppointmentRef
	Binding   wire.AppointmentBinding
	Approval  wire.AppointmentApprovalID
	TodoID    string
	Title     string
	DueAt     *time.Time
	UpdatedAt time.Time
	Done      bool
}

func (database *DB) Appointment(ctx context.Context, owner assistantwire.AppointmentInstallation, ref wire.AppointmentRef) (TodoAppointment, error) {
	row := TodoAppointment{Owner: owner, Ref: ref}
	// Phase A writes both copies together. Only the expected personal reminder
	// can supply an N-1 edit. Compare revisions for equality, never clock order.
	// At the same revision a known projection can prove a change by value.
	// An unmarked pair must agree before we adopt it. Otherwise keep the
	// booking for inspection and leave the call lock without a verified ID.
	var standalone, reconcile bool
	read := func() error {
		return database.QueryRow(ctx, `SELECT a.binding, a.approval_id, COALESCE(t.id,''), a.title, a.due_at,
			COALESCE(a.updated_at, a.installed_at), a.done_at IS NOT NULL,
			a.todo_id IS NULL AND a.projected_todo_id IS NOT DISTINCT FROM '',
			CASE WHEN a.todo_id IS NULL THEN COALESCE(a.projected_todo_id,'') <> ''
				AND (a.due_at IS NOT NULL OR a.done_at IS NOT NULL)
			WHEN t.id IS NULL THEN false
			WHEN a.updated_at IS DISTINCT FROM t.updated_at THEN true
			WHEN a.projected_todo_id IS NULL THEN (a.title,a.due_at,a.done_at) IS NOT DISTINCT FROM (t.title,t.due_at,t.done_at)
			ELSE (a.title,a.due_at,a.done_at) IS DISTINCT FROM (t.title,t.due_at,t.done_at) END
			FROM todo_appointments a LEFT JOIN todos t ON t.id=a.todo_id AND t.item_type='personal' AND t.origin=''
				AND (a.projected_todo_id IS NULL OR a.projected_todo_id=t.id)
			WHERE a.installation=$1 AND a.installed_at=$2 AND a.external_ref=$3`, owner.StorageID, owner.InstalledAt, ref).
			Scan(&row.Binding, &row.Approval, &row.TodoID, &row.Title, &row.DueAt, &row.UpdatedAt, &row.Done, &standalone, &reconcile)
	}
	err := read()
	if err == nil && reconcile {
		err = database.reconcileAppointment(ctx, row)
		if err == nil {
			err = read()
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return TodoAppointment{Owner: owner, Ref: ref}, nil
	}
	if row.TodoID == "" && !standalone {
		// A pre-marker orphan and a broken link cannot authorize a call.
		// Keep the original fields in storage for diagnosis.
		row.DueAt, row.Done = nil, false
	}
	if row.DueAt == nil && !row.Done {
		row.TodoID = ""
	}
	return row, err
}

func (database *DB) reconcileAppointment(ctx context.Context, row TodoAppointment) error {
	lease := database.WriterLease()
	return database.Transaction(ctx, func(tx pgx.Tx) error {
		if err := database.checkWriterLeaseTx(ctx, tx, lease); err != nil {
			return err
		}
		if err := fenceAppointmentTx(ctx, tx, row.Owner); err != nil {
			return err
		}
		if row.TodoID == "" {
			_, err := tx.Exec(ctx, `UPDATE todo_appointments SET due_at=NULL, done_at=NULL, updated_at=clock_timestamp()
				WHERE binding=$1 AND todo_id IS NULL AND projected_todo_id <> ''
				AND (due_at IS NOT NULL OR done_at IS NOT NULL)`, row.Binding)
			return err
		}
		// Lock in the same order as an owner edit. Read the reminder in a fresh
		// statement after any wait so an intervening edit cannot be undone.
		tag, err := tx.Exec(ctx, `SELECT 1 FROM todo_appointments WHERE binding=$1 AND todo_id=$2
			AND (projected_todo_id IS NULL OR projected_todo_id=todo_id) FOR UPDATE`, row.Binding, row.TodoID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		todo, err := getTodo(ctx, tx, row.TodoID, true)
		if err != nil {
			return err
		}
		return syncTodoAppointmentTx(ctx, tx, todo)
	})
}

func (database *DB) AppointmentConflicts(ctx context.Context, except wire.AppointmentBinding, start, end time.Time) ([]time.Time, error) {
	var times []time.Time
	err := database.QueryRow(ctx, `SELECT ARRAY(
		SELECT due_at FROM todo_appointments WHERE todo_id IS NULL AND projected_todo_id=''
			AND done_at IS NULL AND due_at >= $1 AND due_at < $2 AND binding <> $3
		UNION
		SELECT due_at FROM todos t WHERE done_at IS NULL AND due_at >= $1 AND due_at < $2
		AND NOT EXISTS (SELECT FROM todo_appointments a WHERE a.todo_id=t.id AND t.item_type='personal' AND t.origin=''
			AND a.binding=$3 AND (a.projected_todo_id IS NULL OR a.projected_todo_id=t.id)) ORDER BY due_at)`, start, end, except).Scan(&times)
	return times, err
}

func CreateAppointmentTx(ctx context.Context, tx pgx.Tx, row TodoAppointment) error {
	if err := fenceAppointmentTx(ctx, tx, row.Owner); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO todo_appointments (installation, installed_at, external_ref, binding, approval_id, title, due_at, updated_at, projected_todo_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'') ON CONFLICT DO NOTHING`, row.Owner.StorageID, row.Owner.InstalledAt,
		row.Ref, row.Binding, row.Approval, row.Title, row.DueAt, row.UpdatedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrAppointmentChanged
	}
	return checkAppointmentCaller(ctx, row.Owner)
}

func ChangeStandaloneAppointmentTx(ctx context.Context, tx pgx.Tx, row TodoAppointment, due *time.Time, finish bool) error {
	if row.TodoID != "" {
		return ErrAppointmentChanged
	}
	if err := LockAppointmentTx(ctx, tx, row); err != nil {
		return err
	}
	if finish {
		due = row.DueAt
	}
	_, err := tx.Exec(ctx, `UPDATE todo_appointments SET due_at=$2, done_at=CASE WHEN $3 THEN statement_timestamp() END,
		updated_at=statement_timestamp() WHERE binding=$1`, row.Binding, due, finish)
	return err
}

type appointmentGuardKey struct{}

type appointmentDeadlineKey struct{}

func WithAppointmentDeadline(ctx context.Context, deadline time.Time) context.Context {
	return context.WithValue(ctx, appointmentDeadlineKey{}, deadline)
}

func WithAppointmentGuard(ctx context.Context, expected TodoAppointment) context.Context {
	return context.WithValue(ctx, appointmentGuardKey{}, expected)
}

func checkAppointmentCaller(ctx context.Context, owner assistantwire.AppointmentInstallation) error {
	if deadline, ok := ctx.Value(appointmentDeadlineKey{}).(time.Time); ok && !time.Now().Before(deadline) {
		return ErrAppointmentDenied
	}
	if scope, scoped := ctx.Value(appointmentScopeKey{}).(appointmentScope); scoped {
		if scope.revision.Owner != owner || ctx.Err() != nil {
			return ErrAppointmentDenied
		}
		return nil
	}
	if caller, live := assistantwire.AppointmentCaller(ctx); !live || caller != owner {
		return ErrAppointmentDenied
	}
	return nil
}

func checkAppointment(ctx context.Context, row *TodoRow) error {
	expected, guarded := ctx.Value(appointmentGuardKey{}).(TodoAppointment)
	if !guarded {
		return nil
	}
	if expected.TodoID != row.ID || row.DoneAt != nil || row.ItemType != ItemTypePersonal || row.Origin != "" ||
		row.DueAt == nil || !sameMoment(row.DueAt, expected.DueAt) || row.Title != expected.Title {
		return ErrAppointmentChanged
	}
	return checkAppointmentCaller(ctx, expected.Owner)
}

func lockAppointmentStateTx(ctx context.Context, tx pgx.Tx, expected TodoAppointment) error {
	if err := fenceAppointmentTx(ctx, tx, expected.Owner); err != nil {
		return err
	}
	var matched bool
	err := tx.QueryRow(ctx, `SELECT true FROM todo_appointments WHERE installation=$1 AND installed_at=$2
		AND external_ref=$3 AND binding=$4 AND COALESCE(todo_id,'')=$5 AND approval_id=$6 AND due_at=$7
		AND projected_todo_id=$5 AND updated_at=$8 AND done_at IS NULL FOR UPDATE`, expected.Owner.StorageID, expected.Owner.InstalledAt,
		expected.Ref, expected.Binding, expected.TodoID, expected.Approval, expected.DueAt, expected.UpdatedAt).Scan(&matched)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAppointmentChanged
	}
	return err
}

func LockAppointmentTx(ctx context.Context, tx pgx.Tx, expected TodoAppointment) error {
	if err := lockAppointmentStateTx(ctx, tx, expected); err != nil {
		return err
	}
	if expected.TodoID == "" {
		return checkAppointmentCaller(ctx, expected.Owner)
	}
	row, err := getTodo(ctx, tx, expected.TodoID, true)
	if err != nil {
		return err
	}
	return checkAppointment(WithAppointmentGuard(ctx, expected), row)
}

func lockTodoAppointmentTx(ctx context.Context, tx pgx.Tx, id string) (bool, error) {
	if expected, guarded := ctx.Value(appointmentGuardKey{}).(TodoAppointment); guarded {
		if expected.TodoID != id {
			return false, ErrAppointmentChanged
		}
		return true, lockAppointmentStateTx(ctx, tx, expected)
	}
	tag, err := tx.Exec(ctx, `SELECT 1 FROM todo_appointments WHERE todo_id=$1 FOR UPDATE`, id)
	return tag.RowsAffected() != 0, err
}

func syncTodoAppointmentTx(ctx context.Context, tx pgx.Tx, row *TodoRow) error {
	if row.ItemType != ItemTypePersonal || row.Origin != "" {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE todo_appointments SET title=$2, due_at=$3, done_at=$4, updated_at=$5,
		projected_todo_id=todo_id WHERE todo_id=$1 AND (projected_todo_id IS NULL OR projected_todo_id=todo_id)`,
		row.ID, row.Title, row.DueAt, row.DoneAt, row.UpdatedAt)
	return err
}

func cancelTodoAppointmentTx(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, `UPDATE todo_appointments SET todo_id=NULL, due_at=NULL, done_at=NULL, updated_at=clock_timestamp() WHERE todo_id=$1`, id)
	return err
}
