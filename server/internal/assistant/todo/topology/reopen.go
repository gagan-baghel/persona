package topology

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/db"
)

// EditReopening keeps the lifecycle change and the invalidation of the previous
// completion's downstream receipts in the same transaction.
func (w Write) EditReopening(ctx context.Context, id string, edit db.TodoEdit, prerequisites []string) (*db.TodoRow, error) {
	dependents, err := w.satisfiedDependents(ctx, id)
	if err != nil {
		return nil, err
	}
	locked, err := w.Lock(ctx, slices.Concat([]string{id}, dependents, prerequisites))
	if err != nil {
		return nil, err
	}
	row, err := w.Edit(ctx, id, edit)
	if err != nil || row.DoneAt != nil || (locked[id].DoneAt == nil && edit.RestartWorkAt == nil) {
		return row, err
	}

	// An observation may have bound a new satisfied edge before we acquired the source lock.
	current, err := w.satisfiedDependents(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, dependent := range current {
		if _, ok := locked[dependent]; !ok {
			return nil, ErrChanged
		}
	}
	_, err = db.ReopenSatisfiedTodoDoneDependentsTx(ctx, w.tx, id, current, w.at)
	return row, err
}

func (w Write) satisfiedDependents(ctx context.Context, id string) ([]string, error) {
	rows, err := w.tx.Query(ctx, `SELECT todo_id FROM todo_blockers
		WHERE kind = 'todo_done' AND target_ref = $1 AND state IN ('satisfied', 'resolved')`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
