package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/sdk/go/wire"
)

func (store *DB) ExtensionWriteReceipt(ctx context.Context, request wire.WorkspaceRequestID) (json.RawMessage, error) {
	var result json.RawMessage
	var current bool
	err := store.pool.QueryRow(ctx, `SELECT result, expires_at > now() FROM extension_write_receipts WHERE request_id=$1`, request).Scan(&result, &current)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !current || result == nil {
		return nil, ErrExtensionBindingConflict
	}
	return result, nil
}

func (store *DB) ClaimExtensionWrite(ctx context.Context, request wire.WorkspaceRequestID, revision int64, expires time.Time) error {
	tag, err := store.pool.Exec(ctx, `WITH expired AS (
		DELETE FROM extension_write_receipts receipt WHERE expires_at <= now() AND NOT EXISTS (
			SELECT 1 FROM extension_conversation_bindings WHERE revision=receipt.binding_revision AND status='active'
		)
	) INSERT INTO extension_write_receipts(request_id,expires_at,binding_revision)
		SELECT $1,$2,revision FROM extension_conversation_bindings WHERE revision=$3 AND status='active' AND $2::timestamptz > now()
		FOR SHARE ON CONFLICT DO NOTHING`, request, expires, revision)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrExtensionBindingConflict
	}
	return nil
}

func (store *DB) CompleteExtensionWrite(ctx context.Context, request wire.WorkspaceRequestID, result json.RawMessage) error {
	tag, err := store.pool.Exec(ctx, `UPDATE extension_write_receipts SET result=$2 WHERE request_id=$1 AND result IS NULL`, request, result)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrExtensionBindingConflict
	}
	return nil
}
