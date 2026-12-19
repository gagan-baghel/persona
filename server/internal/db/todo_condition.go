package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

var ErrTodoConditionConflict = errors.New("todo condition changed; retry evaluation")

const todoConditionColumns = "todo_id, condition, generation, revision, state, armed, crossing, sample_at, checked_at, proposal_id"

func scanTodoCondition(row pgx.Row) (*assistantwire.TodoConditionBinding, error) {
	var b assistantwire.TodoConditionBinding
	var raw []byte
	if err := row.Scan(&b.TodoID, &raw, &b.Generation, &b.Revision, &b.State, &b.Armed, &b.Crossing, &b.SampleAt, &b.CheckedAt, &b.ProposalID); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &b.Condition); err != nil {
		return nil, err
	}
	return &b, nil
}

func (d *DB) GetTodoCondition(ctx context.Context, todoID string) (*assistantwire.TodoConditionBinding, error) {
	b, err := scanTodoCondition(d.pool.QueryRow(ctx, "SELECT "+todoConditionColumns+" FROM todo_conditions WHERE todo_id=$1", todoID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return b, err
}

func (d *DB) PutTodoCondition(ctx context.Context, todoID string, condition assistantwire.TodoCondition, at time.Time) (*assistantwire.TodoConditionBinding, error) {
	raw, err := json.Marshal(condition)
	if err != nil {
		return nil, err
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var id string
	if err := tx.QueryRow(ctx, "SELECT id FROM todos WHERE id=$1 AND done_at IS NULL FOR UPDATE", todoID).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrTodoNotFound
		}
		return nil, err
	}
	b, err := scanTodoCondition(tx.QueryRow(ctx, `INSERT INTO todo_conditions (todo_id, condition, checked_at) VALUES ($1,$2,$3)
 ON CONFLICT (todo_id) DO UPDATE SET
 condition=EXCLUDED.condition,
 generation=todo_conditions.generation+1, revision=todo_conditions.revision+1,
 state='inconclusive', armed=false, crossing=0, sample_at='epoch', checked_at=EXCLUDED.checked_at, proposal_id=''
 WHERE todo_conditions.condition <> EXCLUDED.condition
 RETURNING `+todoConditionColumns, todoID, raw, at.UTC()))
	if errors.Is(err, pgx.ErrNoRows) {
		b, err = scanTodoCondition(tx.QueryRow(ctx, "SELECT "+todoConditionColumns+" FROM todo_conditions WHERE todo_id=$1", todoID))
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return b, nil
}

// CommitTodoCondition atomically advances an optimistic revision and inserts its crossing, never a decision or close.
func (d *DB) CommitTodoCondition(ctx context.Context, before, after assistantwire.TodoConditionBinding, reopenedAt *time.Time, proposal *TodoReconcileProposal) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var liveReopenedAt *time.Time
	if err := tx.QueryRow(ctx, "SELECT reopened_at FROM todos WHERE id=$1 AND done_at IS NULL FOR UPDATE", before.TodoID).Scan(&liveReopenedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTodoNotFound
		}
		return err
	}
	if (liveReopenedAt == nil) != (reopenedAt == nil) || liveReopenedAt != nil && !liveReopenedAt.Equal(*reopenedAt) {
		return ErrTodoConditionConflict
	}
	tag, err := tx.Exec(ctx, `UPDATE todo_conditions SET revision=revision+1, state=$4, armed=$5, crossing=$6,
 sample_at=$7, checked_at=$8, proposal_id=$9 WHERE todo_id=$1 AND generation=$2 AND revision=$3`,
		before.TodoID, before.Generation, before.Revision, after.State, after.Armed, after.Crossing, after.SampleAt, after.CheckedAt, after.ProposalID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrTodoConditionConflict
	}
	if proposal != nil {
		_, err = tx.Exec(ctx, `INSERT INTO todo_reconcile_proposals (id,todo_id,evidence_fingerprint,payload,state,created_at)
 VALUES ($1,$2,$3,$4,'proposed',$5) ON CONFLICT (todo_id,evidence_fingerprint) DO NOTHING`,
			proposal.ID, proposal.TodoID, proposal.EvidenceFingerprint, proposal.Payload, proposal.CreatedAt)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (d *DB) ListClearedTodoConditions(ctx context.Context) ([]assistantwire.TodoConditionBrief, error) {
	rows, err := d.pool.Query(ctx, `SELECT t.id,t.title,p.payload->>'summary' FROM todo_conditions c
 JOIN todos t ON t.id=c.todo_id JOIN todo_reconcile_proposals p ON p.id=c.proposal_id AND p.todo_id=t.id
 WHERE t.done_at IS NULL AND c.state='cleared' AND p.state='proposed' ORDER BY p.created_at,t.id LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []assistantwire.TodoConditionBrief
	for rows.Next() {
		var b assistantwire.TodoConditionBrief
		if err := rows.Scan(&b.TodoID, &b.Title, &b.Summary); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
