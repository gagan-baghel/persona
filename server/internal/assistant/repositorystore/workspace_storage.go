package repositorystore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

// WorkspaceStorageTask resolves only the task and operation named by a Node
// receipt. Managers never discover physical workspaces by scanning task paths.
func (d *Store) WorkspaceStorageTask(ctx context.Context, todo, op string) (taskworkspace.StorageTask, error) {
	var out taskworkspace.StorageTask
	err := d.Transaction(ctx, func(tx pgx.Tx) error {
		r, err := readTaskWorkspace(ctx, tx, todo, op)
		if err != nil || r == nil {
			return err
		}
		var closed *time.Time
		var title string
		var reopenEpoch int64
		err = tx.QueryRow(ctx, `SELECT title, done_at, reopen_epoch FROM todos WHERE id=$1`, todo).
			Scan(&title, &closed, &reopenEpoch)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var closedAt time.Time
		if closed != nil {
			closedAt = *closed
		}
		merges, err := workspaceDeliveryProofs(ctx, tx, r)
		out = taskworkspace.NewStorageTask(r, title, closedAt, reopenEpoch, merges)
		return err
	})
	return out, err
}
