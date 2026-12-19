package db

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

// CreateSourceTodo commits the source claim and ordinary to-do together. Claims survive deletion,
// so replaying an old source cannot resurrect a to-do the owner deliberately removed.
func (d *DB) CreateSourceTodo(ctx context.Context, scope, source, key string, row TodoRow) (TodoRow, bool, error) {
	var out TodoRow
	var created bool
	if strings.TrimSpace(scope) == "" || strings.TrimSpace(source) == "" || strings.TrimSpace(key) == "" {
		return out, false, errors.New("source scope, source and source_key are required")
	}
	err := d.Transaction(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO todo_source_keys (scope, source, source_key, todo_id)
            VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, scope, source, key, row.ID)
		if err != nil {
			return err
		}
		created = tag.RowsAffected() == 1
		if created {
			if err := CreateTodoTx(ctx, tx, row); err != nil {
				return err
			}
			out = row
			return nil
		}
		var id string
		if err := tx.QueryRow(ctx, `SELECT todo_id FROM todo_source_keys
            WHERE scope = $1 AND source = $2 AND source_key = $3`, scope, source, key).Scan(&id); err != nil {
			return err
		}
		existing, err := getTodo(ctx, tx, id, false)
		if err != nil {
			return err
		}
		out = *existing
		return nil
	})
	return out, created && err == nil, err
}
