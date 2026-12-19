package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// States of a durable mcp.call deduplication receipt (migrations/manager/20261205100000_mcp_call_ops.sql).
const (
	MCPCallOpPending = "pending"
	MCPCallOpDone    = "done"
	MCPCallOpFailed  = "failed"
	MCPCallOpUnknown = "unknown"
)

// MCPCallOp is one durable mcp.call receipt scoped to (MachineID, SessionID, OpID).
type MCPCallOp struct {
	MachineID   string
	SessionID   string
	OpID        string
	Digest      string
	State       string
	Result      json.RawMessage
	CreatedAt   time.Time
	UpdatedAt   time.Time
	RecoveredAt *time.Time
}

// unfinishedMCPCallOp matches a receipt its executor may still finalize: pending, or marked unknown by a next slot's
// RecoverMCPCallOps while the previous slot was still finishing the call, with no result written yet.
const unfinishedMCPCallOp = `(state = 'pending' OR (state = 'unknown' AND recovered_at IS NOT NULL AND result IS NULL))`

// recoverMCPCallOpsSQL is RecoverMCPCallOps's startup statement. It stays answerable from the mcp_call_ops_pending_idx
// partial index (TestPendingMCPCallOpsIndexed verifies the query plan).
const recoverMCPCallOpsSQL = `UPDATE mcp_call_ops SET state = 'unknown', recovered_at = now(), updated_at = now() WHERE state = 'pending'`

// BeginMCPCallOp atomically claims (MachineID, SessionID, OpID). Only the caller that receives claimed == true may
// execute the tool call; any other caller inspects the returned stored receipt.
func (d *DB) BeginMCPCallOp(ctx context.Context, op MCPCallOp) (*MCPCallOp, bool, error) {
	tag, err := d.pool.Exec(ctx, `INSERT INTO mcp_call_ops (machine_id, session_id, op_id, digest)
		VALUES ($1, $2, $3, $4) ON CONFLICT (machine_id, session_id, op_id) DO NOTHING`,
		op.MachineID, op.SessionID, op.OpID, op.Digest)
	if err != nil {
		return nil, false, err
	}
	stored, err := d.MCPCallOp(ctx, op.MachineID, op.SessionID, op.OpID)
	return stored, tag.RowsAffected() == 1, err
}

// MCPCallOp reads one receipt by its scoped key; returns nil, nil when absent.
func (d *DB) MCPCallOp(ctx context.Context, machineID, sessionID, opID string) (*MCPCallOp, error) {
	var op MCPCallOp
	err := d.pool.QueryRow(ctx, `SELECT machine_id, session_id, op_id, digest, state, result, created_at, updated_at,
		CASE WHEN state = 'unknown' AND result IS NULL THEN recovered_at END
		FROM mcp_call_ops WHERE machine_id = $1 AND session_id = $2 AND op_id = $3`,
		machineID, sessionID, opID).Scan(&op.MachineID, &op.SessionID, &op.OpID, &op.Digest,
		&op.State, &op.Result, &op.CreatedAt, &op.UpdatedAt, &op.RecoveredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &op, nil
}

// FinishMCPCallOp records a terminal or unknown outcome once. Like FinishClientOp, it writes over a pending receipt or
// one a next slot's startup marked unknown with recovered_at while the previous slot was still finishing the call.
func (d *DB) FinishMCPCallOp(ctx context.Context, machineID, sessionID, opID, state string, result json.RawMessage) error {
	var payload any
	if len(result) > 0 {
		payload = result
	}
	_, err := d.pool.Exec(ctx, `UPDATE mcp_call_ops SET state = $4, result = $5, recovered_at = NULL, updated_at = now()
		WHERE machine_id = $1 AND session_id = $2 AND op_id = $3 AND `+unfinishedMCPCallOp,
		machineID, sessionID, opID, state, payload)
	return err
}

// ForgetMCPCallOp releases an unfinished receipt after a retryable pre-execution failure so a retry with the same op_id
// can claim and run cleanly.
func (d *DB) ForgetMCPCallOp(ctx context.Context, machineID, sessionID, opID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM mcp_call_ops
		WHERE machine_id = $1 AND session_id = $2 AND op_id = $3 AND `+unfinishedMCPCallOp,
		machineID, sessionID, opID)
	return err
}

// DeleteExpiredMCPCallOp deletes one non-pending receipt created at or before cutoff so an expired op_id can be
// reclaimed without racing an active pending execution.
func (d *DB) DeleteExpiredMCPCallOp(ctx context.Context, machineID, sessionID, opID string, before time.Time) (bool, error) {
	tag, err := d.pool.Exec(ctx, `DELETE FROM mcp_call_ops
		WHERE machine_id = $1 AND session_id = $2 AND op_id = $3 AND state <> 'pending' AND created_at <= $4`,
		machineID, sessionID, opID, before.UTC())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// RecoverMCPCallOps marks pending receipts from a previous manager process as unknown with recovered_at = now(), so a
// previous slot still draining behind the hub edge can still write the final outcome while retries wait within grace.
func (d *DB) RecoverMCPCallOps(ctx context.Context) error {
	_, err := d.pool.Exec(ctx, recoverMCPCallOpsSQL)
	return err
}

// CleanupMCPCallOps removes expired non-pending receipts created at or before the retention cutoff.
func (d *DB) CleanupMCPCallOps(ctx context.Context, before time.Time) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM mcp_call_ops WHERE created_at <= $1 AND state <> 'pending'`, before.UTC())
	return err
}
