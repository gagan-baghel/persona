package db

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// writeAll runs n writes in one transaction, in order (queue adds write i's statements to a batch): one commit, so
// one WAL flush, for all of them instead of one each. When PostgreSQL rejects a row, the writes run again under
// savepoints so only that row is lost: rejected[i] is write i's error, or nil. Failures of the whole transaction,
// including an unconfirmed commit, go back to the caller.
func (d *DB) writeAll(ctx context.Context, n int, queue func(b *pgx.Batch, i int)) (rejected []error, err error) {
	return d.writeBatches(ctx, n, func(tx pgx.Tx, start, end int) error {
		b := &pgx.Batch{}
		for i := start; i < end; i++ {
			queue(b, i)
		}
		return tx.SendBatch(ctx, b).Close()
	})
}

// writeBatches also lets a writer read the rows it will replace inside
// the transaction. A savepoint retry must read its own snapshot again.
func (d *DB) writeBatches(ctx context.Context, n int, write func(pgx.Tx, int, int) error) (rejected []error, err error) {
	if n == 0 {
		return nil, nil
	}
	var rejectedRow bool
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		err := write(tx, 0, n)
		rejectedRow = batchRowRejected(err)
		return err
	})
	if !rejectedRow || n == 1 || ctx.Err() != nil {
		return nil, err
	}
	// A batch stops at its first error, and the transaction with it: find which writes Postgres takes.
	rejected = make([]error, n)
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		for i := range n {
			err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error { // a savepoint
				return write(sp, i, i+1)
			})
			if err != nil && !batchRowRejected(err) {
				return err
			}
			rejected[i] = err
		}
		return nil
	})
	if err != nil || !slices.ContainsFunc(rejected, func(err error) bool { return err != nil }) {
		return nil, err
	}
	return rejected, nil
}

func batchRowRejected(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (strings.HasPrefix(pgErr.Code, "22") || strings.HasPrefix(pgErr.Code, "23"))
}
