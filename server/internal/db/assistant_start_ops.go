package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// AssistantStartOpState is the persisted lifecycle state of a conversation-start deduplication receipt
// (migrations/manager/20261208023734_assistant_start_ops.sql): one of the four values below, a closed set rather than a
// named string, so no other text passes for a state. The column is read with ParseAssistantStartOpState and written
// with String. The zero value is no state: Valid says false.
type AssistantStartOpState struct{ name string }

var (
	AssistantStartOpPending = AssistantStartOpState{"pending"}
	AssistantStartOpDone    = AssistantStartOpState{"done"}
	AssistantStartOpFailed  = AssistantStartOpState{"failed"}
	AssistantStartOpUnknown = AssistantStartOpState{"unknown"}
)

// ParseAssistantStartOpState is the state the state column holds; false for any other text.
func ParseAssistantStartOpState(raw string) (AssistantStartOpState, bool) {
	for _, s := range []AssistantStartOpState{AssistantStartOpPending, AssistantStartOpDone, AssistantStartOpFailed, AssistantStartOpUnknown} {
		if s.name == raw {
			return s, true
		}
	}
	return AssistantStartOpState{}, false
}

// String is the state as the state column holds it ("" for the zero value).
func (s AssistantStartOpState) String() string { return s.name }

// Valid reports whether s is one of the persisted assistant_start_ops states.
func (s AssistantStartOpState) Valid() bool { return s.name != "" }

// AssistantStartOp is one durable POST /api/v1/assistant/conversations receipt keyed by X-Persona-Op-Id.
type AssistantStartOp struct {
	OpID            proto.StartOpID
	Caller          string
	Digest          string
	TargetMachineID wireids.MachineID // Empty before dispatch and on receipts written by older managers.
	State           AssistantStartOpState
	Result          []byte
	CreatedAt       time.Time
	UpdatedAt       time.Time
	RecoveredAt     time.Time
}

// unfinishedAssistantStartOp matches a receipt its executor may still finalize: pending, or marked unknown by a next
// slot's RecoverAssistantStartOps while the previous slot was still finishing the start, with no result written yet.
const unfinishedAssistantStartOp = `(state = 'pending' OR (state = 'unknown' AND recovered_at IS NOT NULL AND result IS NULL))`

// recoverAssistantStartOpsSQL is RecoverAssistantStartOps's startup statement. It stays answerable from the
// assistant_start_ops_pending_idx partial index (TestPendingAssistantStartOpsIndexed verifies the query plan).
const recoverAssistantStartOpsSQL = `UPDATE assistant_start_ops SET state = 'unknown', recovered_at = now(), updated_at = now() WHERE state = 'pending'`

// BeginAssistantStartOp atomically claims op.OpID. Only the caller that receives claimed == true may execute the start;
// any other caller inspects the returned stored receipt.
func (d *DB) BeginAssistantStartOp(ctx context.Context, op AssistantStartOp) (*AssistantStartOp, bool, error) {
	tag, err := d.pool.Exec(ctx, `INSERT INTO assistant_start_ops (op_id, caller, digest)
		VALUES ($1, $2, $3) ON CONFLICT (op_id) DO NOTHING`,
		op.OpID.String(), op.Caller, op.Digest)
	if err != nil {
		return nil, false, err
	}
	stored, err := d.AssistantStartOp(ctx, op.OpID)
	return stored, tag.RowsAffected() == 1, err
}

// AssistantStartOp reads one receipt by its op_id; returns nil, nil when absent.
func (d *DB) AssistantStartOp(ctx context.Context, opID proto.StartOpID) (*AssistantStartOp, error) {
	var op AssistantStartOp
	var rawID, rawState string
	var recoveredAt *time.Time
	err := d.pool.QueryRow(ctx, `SELECT op_id, caller, digest, COALESCE(target_machine_id, ''), state, result, created_at, updated_at,
		CASE WHEN state = 'unknown' AND result IS NULL THEN recovered_at END
		FROM assistant_start_ops WHERE op_id = $1`,
		opID.String()).Scan(&rawID, &op.Caller, &op.Digest, &op.TargetMachineID, &rawState,
		&op.Result, &op.CreatedAt, &op.UpdatedAt, &recoveredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	op.OpID = proto.StartOpID(rawID)
	state, ok := ParseAssistantStartOpState(rawState)
	if !ok {
		return nil, fmt.Errorf("assistant start op %s: unknown state %q", rawID, rawState)
	}
	op.State = state
	if recoveredAt != nil {
		op.RecoveredAt = recoveredAt.UTC()
	}
	return &op, nil
}

// BindAssistantStartTarget authorizes the first dispatch only while the original claim is pending.
// Recovery allows a late finish, but never a new dispatch on an unknown receipt.
func (d *DB) BindAssistantStartTarget(ctx context.Context, opID proto.StartOpID, machine wireids.MachineID) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE assistant_start_ops SET target_machine_id = $2, updated_at = now()
		WHERE op_id = $1 AND state = 'pending' AND target_machine_id IS NULL AND $2 <> ''`,
		opID.String(), machine.String())
	return tag.RowsAffected() == 1, err
}

// FinishAssistantStartOp records a terminal or unknown outcome once. Like FinishClientOp and FinishMCPCallOp, it writes
// over a pending receipt or one a next slot's startup marked unknown with recovered_at while the previous slot was
// still finishing the start.
func (d *DB) FinishAssistantStartOp(ctx context.Context, opID proto.StartOpID, state AssistantStartOpState, result []byte) error {
	var payload any
	if len(result) > 0 {
		payload = result
	}
	_, err := d.pool.Exec(ctx, `UPDATE assistant_start_ops SET state = $2, result = $3, recovered_at = NULL, updated_at = now()
		WHERE op_id = $1 AND `+unfinishedAssistantStartOp,
		opID.String(), state.String(), payload)
	return err
}

// ForgetAssistantStartOp releases an unfinished receipt after a retryable pre-start failure so a retry with the same
// op_id can claim and run cleanly.
func (d *DB) ForgetAssistantStartOp(ctx context.Context, opID proto.StartOpID) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM assistant_start_ops
		WHERE op_id = $1 AND `+unfinishedAssistantStartOp,
		opID.String())
	return err
}

// ReconcileAssistantStartOp upgrades an unknown receipt to done once the node confirms via start.status(op_id) that
// the original conversation started. Already-finalized done/failed or active pending rows are left unchanged.
func (d *DB) ReconcileAssistantStartOp(ctx context.Context, opID proto.StartOpID, machine wireids.MachineID, result []byte) error {
	var payload any
	if len(result) > 0 {
		payload = result
	}
	_, err := d.pool.Exec(ctx, `UPDATE assistant_start_ops SET state = 'done', result = $2, recovered_at = NULL, updated_at = now()
		WHERE op_id = $1 AND state = 'unknown' AND target_machine_id = $3`,
		opID.String(), payload, machine.String())
	return err
}

// DeleteExpiredAssistantStartOp deletes one non-pending receipt created at or before cutoff so an expired op_id can be
// reclaimed without racing an active pending execution.
func (d *DB) DeleteExpiredAssistantStartOp(ctx context.Context, opID proto.StartOpID, before time.Time) (bool, error) {
	tag, err := d.pool.Exec(ctx, `DELETE FROM assistant_start_ops
		WHERE op_id = $1 AND state <> 'pending' AND created_at <= $2`,
		opID.String(), before.UTC())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// RecoverAssistantStartOps marks pending receipts from a previous manager process as unknown with recovered_at = now(),
// so a previous slot still draining behind the hub edge can still write the final outcome while retries wait within grace.
func (d *DB) RecoverAssistantStartOps(ctx context.Context) error {
	_, err := d.pool.Exec(ctx, recoverAssistantStartOpsSQL)
	return err
}

// CleanupAssistantStartOps removes expired non-pending receipts created at or before the retention cutoff.
func (d *DB) CleanupAssistantStartOps(ctx context.Context, before time.Time) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM assistant_start_ops WHERE created_at <= $1 AND state <> 'pending'`, before.UTC())
	return err
}
