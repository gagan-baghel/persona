package db

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

// PromoteRelayLater atomically moves exactly the claimed quiet rows into assistant.relay.
// A stale queue revision or consumed row leaves both stores unchanged.
func (d *DB) PromoteRelayLater(ctx context.Context, conversation string, ids []int64, expected int64, state json.RawMessage) (int64, bool, error) {
	if conversation == "" || len(ids) == 0 {
		return 0, false, errors.New("relay promotion requires a conversation and rows")
	}
	raw, err := marshalSettingJSONB("assistant.relay", state)
	if err != nil {
		return 0, false, err
	}
	var revision int64
	var saved bool
	conflict := errors.New("relay promotion changed")
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := d.checkRelayLaterLeaseTx(ctx, tx); err != nil {
			return err
		}
		var err error
		revision, saved, err = compareSettingRevisionRow(ctx, tx, d.settingsTable(), "assistant.relay", expected, raw)
		if err != nil {
			return err
		}
		if !saved {
			return conflict
		}
		removed, err := tx.Exec(ctx, "DELETE FROM assistant_relay_later WHERE conversation_id = $1 AND id = ANY($2)", conversation, ids)
		if err != nil {
			return err
		}
		if removed.RowsAffected() != int64(len(ids)) {
			return conflict
		}
		// Cancel the durable deadline in this transaction too; a crash must not leave an orphan wake.
		_, err = tx.Exec(ctx, `UPDATE `+d.settingsTable()+` SET value = jsonb_set(
            jsonb_set(value, '{waits}', COALESCE((SELECT jsonb_agg(w) FROM jsonb_array_elements(value->'waits') w
                WHERE NOT (w->>'kind' = 'conversation_fanout_wake' AND w->'fanout'->>'target' = $1)), '[]'::jsonb)),
            '{revision}', to_jsonb(COALESCE((value->>'revision')::bigint, 0) + 1)), revision = revision + 1
            WHERE key = 'assistant.delayed_waits'
            AND EXISTS (SELECT 1 FROM jsonb_array_elements(value->'waits') w
                WHERE w->>'kind' = 'conversation_fanout_wake' AND w->'fanout'->>'target' = $1)
            AND NOT EXISTS (SELECT 1 FROM assistant_relay_later WHERE conversation_id = $1 AND deferred_wake)`, conversation)
		return err
	})
	if errors.Is(err, conflict) {
		return 0, false, nil
	}
	return revision, err == nil && saved, err
}
