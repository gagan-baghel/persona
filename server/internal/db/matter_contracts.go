package db

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// MatterContract reads the root projection. An absent row (including a task
// promoted by a legacy writer) is distinct from a self-contained contract.
func (d *DB) MatterContract(ctx context.Context, root string) (state string, single bool, err error) {
	err = d.QueryRow(ctx, "SELECT invariant_state, self_contained FROM matter_contracts WHERE todo_id=$1", root).Scan(&state, &single)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return
}

// BindMatterSteps repairs a missing or stale projection after an older
// manager attached a child. Only the database can attest the live link.
// No review is written here and the owner's deadline is never replaced.
func (d *DB) BindMatterSteps(ctx context.Context, root string) error {
	lease := d.WriterLease()
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		if err := d.checkWriterLeaseTx(ctx, tx, lease); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO matter_contracts(todo_id,self_contained)
 SELECT t.id,false FROM todos t
 WHERE t.id=$1 AND t.part_of='' AND t.done_at IS NULL AND t.kind<>'concern'
 AND NOT starts_with(t.id,'todo_ask_') AND NOT starts_with(t.id,'todo_od_')
 AND t.item_type IS DISTINCT FROM 'personal'
 AND EXISTS (SELECT 1 FROM todos c WHERE c.part_of=t.id AND c.done_at IS NULL)
 ON CONFLICT (todo_id) DO UPDATE SET self_contained=false,updated_at=CASE WHEN matter_contracts.invariant_state IN ('violation','escalated') THEN matter_contracts.updated_at ELSE now() END
 WHERE matter_contracts.invariant_state<>'closed'`, root)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrTodoStateConflict
		}
		return err
	})
}

// RegisterMatterHandoff retries the same transfer without losing its receipt.
// A change of destination must be acknowledged by the new recipient.
func (d *DB) RegisterMatterHandoff(ctx context.Context, step, from, to string) error {
	lease := d.WriterLease()
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		if err := d.checkWriterLeaseTx(ctx, tx, lease); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO matter_handoffs (todo_id,from_conversation,to_conversation)
 SELECT id,$2,$3 FROM todos WHERE id=$1 AND part_of<>'' AND done_at IS NULL AND $2<>'' AND $3<>'' AND $2<>$3
 ON CONFLICT (todo_id) DO UPDATE SET from_conversation=$2,to_conversation=$3,updated_at=now(),
 acked_at=CASE WHEN matter_handoffs.from_conversation=$2 AND matter_handoffs.to_conversation=$3 THEN matter_handoffs.acked_at END`, step, from, to)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrTodoNotFound
		}
		return err
	})
}

// AckMatterHandoff accepts only the current receiving conversation.
func (d *DB) AckMatterHandoff(ctx context.Context, step, to string, at time.Time) error {
	lease := d.WriterLease()
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		if err := d.checkWriterLeaseTx(ctx, tx, lease); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE matter_handoffs SET acked_at=COALESCE(acked_at,$3),updated_at=now()
 WHERE todo_id=$1 AND to_conversation=$2 AND to_conversation<>''
 AND EXISTS (SELECT 1 FROM todos WHERE id=$1 AND part_of<>'' AND done_at IS NULL)`, step, to, at)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrTodoNotFound
		}
		return err
	})
}

// projectMatterTx runs inside the create/edit transaction, including splits.
// A split is sticky. Finishing or moving one step cannot erase its history.
func projectMatterTx(ctx context.Context, tx pgx.Tx, t TodoRow, creating bool) error {
	if err := checkProjectionWriter(ctx, tx); err != nil {
		return err
	}
	if t.PartOf != "" {
		if _, err := tx.Exec(ctx, `UPDATE matter_contracts SET self_contained=false,updated_at=CASE WHEN matter_contracts.invariant_state IN ('violation','escalated') THEN matter_contracts.updated_at ELSE now() END WHERE todo_id=$1 AND self_contained`, t.PartOf); err != nil {
			return err
		}
		if creating {
			return nil
		}
	}
	if t.PartOf != "" || t.Kind == KindConcern || t.ItemType == ItemTypePersonal || strings.HasPrefix(t.ID, "todo_ask_") || strings.HasPrefix(t.ID, "todo_od_") || t.DoneAt != nil {
		if creating {
			return nil
		}
		return projectMatterReviewTx(ctx, tx, t.ID, true, nil)
	}
	if t.ItemType != ItemTypeTask && t.Origin == "" && t.PlanID == "" && t.Kind != ItemTypeTask && len(t.After) == 0 && t.WaitingKind == "" {
		return nil
	}
	var due *time.Time
	if creating {
		due = t.DueAt
	}
	_, err := tx.Exec(ctx, `INSERT INTO matter_contracts(todo_id,self_contained,owner_due_at)
 VALUES ($1,NOT EXISTS(SELECT 1 FROM todos WHERE part_of=$1),$2)
 ON CONFLICT (todo_id) DO UPDATE SET invariant_state='ok',updated_at=now()
 WHERE matter_contracts.invariant_state='closed'`, t.ID, due)
	return err
}

// Never infer an owner deadline from later estimates or ledger revisions.
// Merged tasks, ordinary reviews and reopens share this lifecycle projection.
func projectMatterReviewTx(ctx context.Context, tx pgx.Tx, id string, closed bool, ledger *TodoSupervisionRow) error {
	if err := checkProjectionWriter(ctx, tx); err != nil {
		return err
	}
	if closed {
		_, err := tx.Exec(ctx, `UPDATE matter_contracts SET invariant_state='closed',park_streak=0,updated_at=now() WHERE todo_id=$1 AND invariant_state<>'closed'`, id)
		return err
	}
	var streak int
	if ledger != nil && ledger.State == "parked" && len(ledger.Reviews) > 0 {
		var reviews []struct {
			Parks int `json:"parks"`
		}
		if err := json.Unmarshal(ledger.Reviews, &reviews); err != nil {
			return err
		}
		if len(reviews) > 0 {
			streak = max(0, reviews[len(reviews)-1].Parks)
		}
	}
	_, err := tx.Exec(ctx, `UPDATE matter_contracts SET invariant_state=CASE WHEN invariant_state='closed' THEN 'ok' ELSE invariant_state END,
 park_streak=$2,updated_at=CASE WHEN invariant_state IN ('violation','escalated') THEN updated_at ELSE now() END WHERE todo_id=$1 AND (invariant_state='closed' OR park_streak<>$2)
 AND EXISTS (SELECT 1 FROM todos WHERE id=$1 AND part_of='' AND item_type IS DISTINCT FROM 'personal')`, id, streak)
	return err
}
