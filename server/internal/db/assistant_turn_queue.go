package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// AssistantTurn is the manager's durable first-turn or Inbox handoff receipt.
// The input is cleared when the turn and any requested Inbox changes are confirmed.
type AssistantTurn struct {
	ID, DeviceID, Digest, State, TargetKey string
	Input, Result                          json.RawMessage
	UpdatedAt                              time.Time
}

const assistantTurnColumns = `id::text, device_id, digest, state, target_key, input, result, updated_at`

func scanAssistantTurn(row pgx.Row) (*AssistantTurn, error) {
	var turn AssistantTurn
	err := row.Scan(&turn.ID, &turn.DeviceID, &turn.Digest, &turn.State, &turn.TargetKey, &turn.Input, &turn.Result, &turn.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &turn, err
}

func insertAssistantTurn(ctx context.Context, query conversationQuerier, t AssistantTurn) (*AssistantTurn, error) {
	return scanAssistantTurn(query.QueryRow(ctx, `INSERT INTO assistant_turn_queue (id, device_id, digest, input, target_key)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (id) DO NOTHING RETURNING `+assistantTurnColumns, t.ID, t.DeviceID, t.Digest, t.Input, t.TargetKey))
}

func (d *DB) EnqueueAssistantTurn(ctx context.Context, t AssistantTurn) (*AssistantTurn, error) {
	row, err := insertAssistantTurn(ctx, d.pool, t)
	if err != nil || row != nil {
		return row, err
	}
	return d.AssistantTurn(ctx, t.ID)
}

func (d *DB) AssistantTurn(ctx context.Context, id string) (*AssistantTurn, error) {
	return scanAssistantTurn(d.pool.QueryRow(ctx, `SELECT `+assistantTurnColumns+` FROM assistant_turn_queue WHERE id = $1`, id))
}

// ClaimAssistantTurn starts one new turn or resumes Inbox bookkeeping after a
// confirmed delivery. A claim that lost its executor cannot dispatch again.
func (d *DB) ClaimAssistantTurn(ctx context.Context) (*AssistantTurn, error) {
	return scanAssistantTurn(d.pool.QueryRow(ctx, `WITH next AS (
		SELECT ready.id AS claim_id FROM assistant_turn_queue AS ready
		WHERE ready.state IN ('queued', 'recording') AND ready.updated_at <= now()
		  AND (ready.target_key = '' OR ready.result IS NOT NULL OR NOT EXISTS (
		    SELECT 1 FROM assistant_turn_queue AS prior
		    WHERE prior.target_key = ready.target_key AND prior.target_key <> ''
		      AND prior.state IN ('queued', 'running') AND prior.result IS NULL
		      AND (prior.created_at, prior.id) < (ready.created_at, ready.id)
		  ))
		ORDER BY ready.created_at, ready.id LIMIT 1 FOR UPDATE OF ready SKIP LOCKED
	)
	UPDATE assistant_turn_queue SET state = 'running', updated_at = now() FROM next
	WHERE assistant_turn_queue.id = next.claim_id RETURNING `+assistantTurnColumns))
}

// SettleAssistantTurn fences late completions by the timestamp of their claim.
// A record retry carries the original successful delivery result and no prompt.
func (d *DB) SettleAssistantTurn(ctx context.Context, t AssistantTurn, state string, result json.RawMessage, delay time.Duration) error {
	_, err := d.pool.Exec(ctx, `UPDATE assistant_turn_queue
		SET state = $3, result = $4, updated_at = now() + $5::bigint * interval '1 millisecond',
		    input = CASE WHEN $3 IN ('done', 'failed') THEN NULL
		                 WHEN $3 = 'recording' THEN input #- '{handoff,text}' #- '{handoff,images}' ELSE input END
		WHERE id = $1 AND state = 'running' AND updated_at = $2`,
		t.ID, t.UpdatedAt, state, result, delay.Milliseconds())
	return err
}

// RecoverAssistantTurns runs periodically. A stale claim may already have sent
// input, while a saved result can safely resume its bookkeeping.
func (d *DB) RecoverAssistantTurns(ctx context.Context, stale, expired time.Time) error {
	_, err := d.pool.Exec(ctx, `WITH recovered AS (
		UPDATE assistant_turn_queue SET state = CASE WHEN result IS NULL THEN 'unknown' ELSE 'recording' END, updated_at = now()
		WHERE state = 'running' AND updated_at < $1
	)
	DELETE FROM assistant_turn_queue WHERE state IN ('done', 'failed', 'unknown') AND updated_at < $2`, stale, expired)
	return err
}
