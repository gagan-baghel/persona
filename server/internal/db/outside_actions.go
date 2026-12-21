package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

var ErrActionConsumed = errors.New("action already claimed or consumed")

type OutsideActionWrite struct {
	ID, Caller, Key  string
	Create           bool
	Target, Priority string
	Receipt          *assistantwire.ActionReceipt
}

func (d *DB) SaveOutsideAction(ctx context.Context, write OutsideActionWrite, asks, outside any) (*TodoRow, error) {
	if write.ID == "" || write.Caller == "" || write.Key == "" || write.Receipt == nil {
		return nil, ErrActionConsumed
	}
	final := !write.Receipt.FinishedAt.IsZero()
	var changed *TodoRow
	err := d.TransactionContext(ctx, func(ctx context.Context, tx pgx.Tx) error {
		query := `UPDATE assistant_action_claims SET consumed=$4
			WHERE decision_id=$1 AND caller=$2 AND key_digest=$3 AND NOT consumed`
		if write.Create {
			query = `INSERT INTO assistant_action_claims(decision_id,caller,key_digest,consumed)
				VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`
		}
		tag, err := tx.Exec(ctx, query, write.ID, write.Caller, write.Key, final)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrActionConsumed
		}
		if write.Target != "" {
			if write.Create || !final {
				return ErrActionConsumed
			}
			changed, err = d.applyOutsidePriority(ctx, tx, write.Target, write.Priority, write.Receipt.ExpectedVersion, func(status assistantwire.ActionStatus, version int64) {
				write.Receipt.Status, write.Receipt.CurrentVersion = status, version
			})
			if err != nil {
				return err
			}
		}
		return d.PutAcceptanceSettingsTx(ctx, tx, asks, outside)
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

func (d *DB) applyOutsidePriority(ctx context.Context, tx pgx.Tx, target, priority string, expected int64, finish func(assistantwire.ActionStatus, int64)) (*TodoRow, error) {
	row, err := LockTodoTx(ctx, tx, target)
	if errors.Is(err, ErrTodoNotFound) {
		finish("target_missing", 0)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	version := row.UpdatedAt.UnixMicro()
	if version != expected {
		finish("version_conflict", version)
		return nil, nil
	}
	if row.DoneAt != nil {
		finish("target_closed", version)
		return nil, nil
	}
	if priority == "normal" {
		priority = ""
	} else if priority != PriorityHigh && priority != PriorityLow {
		return nil, errors.New("invalid action priority")
	}
	edit := TodoEdit{Priority: &priority}
	if row.OwnerRequested && priority == PriorityLow {
		edit.OwnerPriorityOverride = new(true)
	}
	at := time.UnixMicro(max(time.Now().UnixMicro(), version+1)).UTC()
	row, err = EditTodoTx(ctx, tx, target, edit, at, d.todoState)
	if err != nil {
		return nil, err
	}
	finish("executed", row.UpdatedAt.UnixMicro())
	return row, nil
}
