package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// TodoVisualRow is the durable, source-revisioned UI v14 view and its mandatory text fallback.
type TodoVisualRow struct {
	TodoID               string
	View                 json.RawMessage
	Summary              string
	SourceRev            time.Time // monotonic high-water floor for legacy explicit writes
	ObservedRev          time.Time // external-freshness bound actually rendered by this canvas
	SourceHash           string
	ObservationHash      string
	Revision             int64
	ExpectedRevision     *int64 // nil skips CAS; -1 requires absence, >=0 requires that row revision
	SourceConversationID *string
	GeneratedBy          string
	UpdatedAt            time.Time
}

// ErrTodoVisualSourceRevStale rejects a late write without changing the current stored visual.
var (
	ErrTodoVisualSourceRevStale = errors.New("todo visual source revision is older than the stored revision")
	ErrInvalidTodoVisual        = errors.New("invalid todo visual storage shape")
)

// UpsertTodoVisual replaces only the visual sidecar. It deliberately does not update todos.updated_at.
// The row-lock-qualified conflict update is monotonic: equal revisions allow a refresh; older ones conflict.
func (d *DB) UpsertTodoVisual(ctx context.Context, r TodoVisualRow) error {
	query := `INSERT INTO todo_visuals
		(todo_id, view, summary, source_rev, observed_rev, source_hash, observation_hash, source_conversation_id, generated_by, updated_at)
		SELECT $1, $2, $3, $4, $4, $8, $10, $5, $6, $7
		WHERE ($9::bigint IS NULL OR $9 < 0 OR EXISTS (
			SELECT 1 FROM todo_visuals WHERE todo_id = $1 AND revision = $9
		))
		ON CONFLICT (todo_id) DO UPDATE SET view=EXCLUDED.view, summary=EXCLUDED.summary,
			source_rev=GREATEST(todo_visuals.source_rev, EXCLUDED.source_rev), observed_rev=EXCLUDED.observed_rev,
			source_hash=EXCLUDED.source_hash, observation_hash=EXCLUDED.observation_hash,
			source_conversation_id=EXCLUDED.source_conversation_id,
			generated_by=EXCLUDED.generated_by, updated_at=EXCLUDED.updated_at, revision=todo_visuals.revision+1
			WHERE (($9::bigint IS NOT NULL AND $8 <> '') OR todo_visuals.source_rev <= EXCLUDED.source_rev)
			  AND ($9::bigint IS NULL OR todo_visuals.revision = $9)`
	tag, err := d.pool.Exec(ctx, query,
		r.TodoID, r.View, r.Summary, r.SourceRev, r.SourceConversationID, r.GeneratedBy, r.UpdatedAt,
		r.SourceHash, r.ExpectedRevision, r.ObservationHash)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrTodoVisualSourceRevStale
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23503":
			return ErrTodoNotFound
		case "23514":
			return ErrInvalidTodoVisual
		}
	}
	return err
}

// GetTodoVisual returns false when the to-do has no adaptive visual.
func (d *DB) GetTodoVisual(ctx context.Context, todoID string) (TodoVisualRow, bool, error) {
	var r TodoVisualRow
	err := d.pool.QueryRow(ctx, `SELECT todo_id, view, summary, source_rev, observed_rev, source_hash, observation_hash,
		revision, source_conversation_id, generated_by, updated_at
		FROM todo_visuals WHERE todo_id=$1`, todoID).Scan(&r.TodoID, &r.View, &r.Summary, &r.SourceRev,
		&r.ObservedRev, &r.SourceHash, &r.ObservationHash, &r.Revision, &r.SourceConversationID, &r.GeneratedBy, &r.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return TodoVisualRow{}, false, nil
	}
	return r, err == nil, err
}
