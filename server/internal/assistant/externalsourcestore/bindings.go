package externalsourcestore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

var (
	ErrBindingExists   = errors.New("this target is already bound to this external source")
	ErrBindingNotFound = errors.New("external source binding not found")
	ErrChangeStale     = errors.New("external source settings changed before the update")
	ErrBindingManaged  = errors.New("rebind the Inbox entity to change its source or task")
)

// Store uses the manager's pool. References and write inputs have already been normalized by the domain adapter.
type Store struct{ database *db.DB }

func New(database *db.DB) *Store { return &Store{database: database} }

func (s *Store) CreateExternalBinding(ctx context.Context, in assistantwire.ExternalBindingInput) (assistantwire.ExternalBinding, error) {
	return insertExternalBinding(ctx, s.database, in, "")
}

// BindInboxTaskTx sets the explicit follow-up policy and returns the stable binding for its task link.
func BindInboxTaskTx(ctx context.Context, tx pgx.Tx, in assistantwire.ExternalBindingInput) (assistantwire.ExternalBinding, error) {
	return insertExternalBinding(ctx, tx, in, `ON CONFLICT ON CONSTRAINT assistant_external_binding_unique
		DO UPDATE SET policy = assistant_external_bindings.policy || EXCLUDED.policy`)
}

func insertExternalBinding(ctx context.Context, w bindingWriter, in assistantwire.ExternalBindingInput, conflict string) (assistantwire.ExternalBinding, error) {
	var out assistantwire.ExternalBinding
	out.ExternalBindingInput = in
	err := w.QueryRow(ctx, `
		INSERT INTO assistant_external_bindings (external_ref, target_kind, target_id, policy)
		VALUES ($1, $2, $3, $4) `+conflict+` RETURNING id, policy`, in.ExternalRef, in.TargetKind, in.TargetID, in.Policy).Scan(&out.ID, &out.Policy)
	return out, bindingError(err)
}

func (s *Store) UpdateExternalBinding(ctx context.Context, id assistantwire.ExternalBindingID, in assistantwire.ExternalBindingInput) (assistantwire.ExternalBinding, error) {
	var out assistantwire.ExternalBinding
	err := s.database.Transaction(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT id FROM assistant_external_bindings WHERE id = $1 FOR UPDATE`, id).Scan(&id); err != nil {
			return bindingError(err)
		}
		var err error
		out, err = updateExternalBinding(ctx, tx, id, in)
		return err
	})
	return out, err
}

type bindingWriter interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func updateExternalBinding(ctx context.Context, tx pgx.Tx, id assistantwire.ExternalBindingID, in assistantwire.ExternalBindingInput) (assistantwire.ExternalBinding, error) {
	out := assistantwire.ExternalBinding{ExternalBindingInput: in}
	// The caller holds the binding lock. A concurrent Inbox bind commits its mirror before this statement reads it.
	err := tx.QueryRow(ctx, `
		UPDATE assistant_external_bindings SET external_ref = $2, target_kind = $3, target_id = $4, policy = $5
		WHERE id = $1 AND ((external_ref, target_kind, target_id) = ($2, $3, $4) OR NOT EXISTS (
			SELECT 1 FROM task_links l WHERE l.task_id = assistant_external_bindings.target_id
			  AND l.kind = $6 AND l.external_ref = $7))
		RETURNING id`, id, in.ExternalRef, in.TargetKind, in.TargetID, in.Policy,
		db.TaskLinkExternalBindingKind, db.TaskLinkBindingRefPrefix+string(id)).Scan(&out.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrBindingManaged
	}
	return out, bindingError(err)
}

func (s *Store) DeleteExternalBinding(ctx context.Context, id assistantwire.ExternalBindingID) error {
	return s.database.Transaction(ctx, func(tx pgx.Tx) error { return deleteExternalBinding(ctx, tx, id) })
}

func deleteExternalBinding(ctx context.Context, tx pgx.Tx, id assistantwire.ExternalBindingID) error {
	var task assistantwire.ExternalTargetID
	if err := tx.QueryRow(ctx, `DELETE FROM assistant_external_bindings WHERE id = $1 RETURNING target_id`, id).Scan(&task); err != nil {
		return bindingError(err)
	}
	_, err := tx.Exec(ctx, `DELETE FROM task_links WHERE task_id = $1 AND kind = $2 AND external_ref = $3`,
		task, db.TaskLinkExternalBindingKind, db.TaskLinkBindingRefPrefix+string(id))
	return err
}

// ChangeExternalBinding edits or removes exactly the binding shown for approval.
func (s *Store) ChangeExternalBinding(ctx context.Context, before assistantwire.ExternalBinding, after *assistantwire.ExternalBindingInput) error {
	return s.database.Transaction(ctx, func(tx pgx.Tx) error {
		var id assistantwire.ExternalBindingID
		err := tx.QueryRow(ctx, `
			SELECT id FROM assistant_external_bindings
			WHERE id = $1 AND external_ref = $2 AND target_kind = $3 AND target_id = $4 AND policy = $5
			FOR UPDATE`, before.ID, before.ExternalRef, before.TargetKind, before.TargetID, before.Policy).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrChangeStale
		}
		if err != nil {
			return err
		}
		if after == nil {
			return deleteExternalBinding(ctx, tx, id)
		}
		_, err = updateExternalBinding(ctx, tx, id, *after)
		return err
	})
}

func bindingError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrBindingNotFound
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.ConstraintName {
		case "assistant_external_binding_unique":
			return ErrBindingExists
		case "assistant_external_binding_todo":
			return db.ErrTodoNotFound
		case "assistant_external_binding_watch":
			return ErrWatchNotFound
		}
	}
	return err
}

func (s *Store) ListExternalBindings(ctx context.Context, kind assistantwire.ExternalTargetKind, target assistantwire.ExternalTargetID, provider assistantwire.ExternalProvider, ref *assistantwire.ExternalRef) ([]assistantwire.ExternalBinding, error) {
	list := []assistantwire.ExternalBinding{}
	err := s.database.Transaction(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, external_ref, target_kind, target_id, policy FROM assistant_external_bindings
			WHERE ($1 = '' OR target_kind = $1) AND ($2 = '' OR target_id = $2)
			  AND ($3 = '' OR external_ref->>'provider' = $3) AND ($4::jsonb IS NULL OR external_ref = $4)
			ORDER BY external_ref, target_kind, target_id`, kind, target, provider, ref)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			b, err := scanBinding(rows)
			if err != nil {
				return err
			}
			list = append(list, b)
		}
		return rows.Err()
	})
	return list, err
}

func scanBinding(row pgx.Row) (assistantwire.ExternalBinding, error) {
	var b assistantwire.ExternalBinding
	err := row.Scan(&b.ID, &b.ExternalRef, &b.TargetKind, &b.TargetID, &b.Policy)
	return b, err
}
