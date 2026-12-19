package taskapp

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/todohandoff"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

func readPersonalTodoSnapshot(ctx context.Context, tx pgx.Tx, id modapi.PersonalTodoID) (personalTodoSnapshot, error) {
	row, err := db.LockTodoTx(ctx, tx, string(id))
	if err != nil {
		return personalTodoSnapshot{}, err
	}
	raw, err := db.PersonalTodoMaterialReceiptsTx(ctx, tx, row.ID)
	if err != nil {
		return personalTodoSnapshot{}, err
	}
	work, err := todoExecutionIDs(ctx, tx, []string{row.ID})
	if err != nil {
		return personalTodoSnapshot{}, err
	}
	class := ClassifyTodo(*row, raw != nil, work[row.ID])
	if !class.HasPersonal() {
		return personalTodoSnapshot{}, modapi.ErrPersonalTodoNotFound
	}
	receipts, err := PersonalTodoMaterials(row.Title, row.Notes, raw)
	return personalTodoSnapshot{ID: modapi.PersonalTodoID(row.ID), Title: row.Title, Notes: row.Notes, OwnerRequested: row.OwnerRequested,
		OwnerPriorityOverride: row.OwnerPriorityOverride, AlreadyTask: class.HasTask(), Receipts: receipts}, err
}

// DelegatePersonalTodo is the shared-ledger adapter. Hold the source lock
// through the task transaction. Only the host supplies the caller's scope.
func DelegatePersonalTodo(ctx context.Context, tx pgx.Tx, id modapi.PersonalTodoID, scope todohandoff.DelegationScope, task *db.TodoRow) (modapi.PersonalTodoDelegation, bool, error) {
	source, err := readPersonalTodoSnapshot(ctx, tx, id)
	if err != nil {
		return modapi.PersonalTodoDelegation{}, false, err
	}
	return source.delegate(ctx, tx, scope, task)
}
