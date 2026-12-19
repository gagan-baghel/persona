package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Prepared approval lifecycle states stored in prepared_approvals.state (#21461).
const (
	PreparedApprovalPending   = "pending"
	PreparedApprovalExecuting = "executing"
	PreparedApprovalCompleted = "completed"
	PreparedApprovalDenied    = "denied"
	PreparedApprovalCancelled = "cancelled"
	PreparedApprovalExpired   = "expired"
	PreparedApprovalFailed    = "failed"
)

// SavePreparedApproval persists a durable prepared approval descriptor in pending state.
// An existing active (pending or executing) row under the same interaction_id is never overwritten.
func (d *DB) SavePreparedApproval(
	ctx context.Context,
	interactionID string,
	createdAt, expiresAt time.Time,
	family, toolName, machineID, sessionID, idempotencyToken string,
	envelope []byte,
) error {
	if interactionID == "" || family == "" || toolName == "" || idempotencyToken == "" || len(envelope) == 0 {
		return errors.New("incomplete prepared approval record")
	}
	tag, err := d.pool.Exec(ctx, `
		INSERT INTO prepared_approvals (
			interaction_id, created_at, expires_at, family, tool_name,
			machine_id, session_id, idempotency_token, state, envelope, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'pending', $9::jsonb, now())
		ON CONFLICT (interaction_id) DO UPDATE SET
			created_at = EXCLUDED.created_at,
			expires_at = EXCLUDED.expires_at,
			family = EXCLUDED.family,
			tool_name = EXCLUDED.tool_name,
			machine_id = EXCLUDED.machine_id,
			session_id = EXCLUDED.session_id,
			idempotency_token = EXCLUDED.idempotency_token,
			state = 'pending',
			envelope = EXCLUDED.envelope,
			updated_at = now()
		WHERE prepared_approvals.created_at < EXCLUDED.created_at
		  AND prepared_approvals.state NOT IN ('pending', 'executing')`,
		interactionID, createdAt.UTC(), expiresAt.UTC(), family, toolName,
		machineID, sessionID, idempotencyToken, envelope,
	)
	if err != nil {
		return fmt.Errorf("save prepared approval %s: %w", interactionID, err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("prepared approval %s already has an active or newer occurrence", interactionID)
	}
	return nil
}

// UpdatePreparedApprovalExpiry extends or updates a pending prepared approval's expiry
// timestamp (for example, when transitioning from the 75s initial wait into the 24h window).
func (d *DB) UpdatePreparedApprovalExpiry(ctx context.Context, interactionID string, createdAt, expiresAt time.Time, envelope []byte) error {
	var (
		tag interface{ RowsAffected() int64 }
		err error
	)
	if len(envelope) > 0 {
		tag, err = d.pool.Exec(ctx, `
			UPDATE prepared_approvals
			SET expires_at = $3, envelope = $4::jsonb, updated_at = now()
			WHERE interaction_id = $1 AND created_at = $2 AND state = 'pending'`,
			interactionID, createdAt.UTC(), expiresAt.UTC(), envelope,
		)
	} else {
		tag, err = d.pool.Exec(ctx, `
			UPDATE prepared_approvals
			SET expires_at = $3, updated_at = now()
			WHERE interaction_id = $1 AND created_at = $2 AND state = 'pending'`,
			interactionID, createdAt.UTC(), expiresAt.UTC(),
		)
	}
	if err != nil {
		return fmt.Errorf("update prepared approval expiry %s: %w", interactionID, err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("prepared approval %s is no longer pending for expiry update", interactionID)
	}
	return nil
}

// GetPreparedApproval loads one prepared approval row by interaction ID.
func (d *DB) GetPreparedApproval(ctx context.Context, interactionID string) (state string, createdAt, expiresAt time.Time, envelope []byte, found bool, err error) {
	err = d.pool.QueryRow(ctx, `
		SELECT state, created_at, expires_at, envelope
		FROM prepared_approvals
		WHERE interaction_id = $1`, interactionID,
	).Scan(&state, &createdAt, &expiresAt, &envelope)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, time.Time{}, nil, false, nil
	}
	if err != nil {
		return "", time.Time{}, time.Time{}, nil, false, fmt.Errorf("get prepared approval %s: %w", interactionID, err)
	}
	return state, createdAt.UTC(), expiresAt.UTC(), envelope, true, nil
}

// ClaimPreparedApprovalExecution atomically transitions a pending, unexpired prepared
// approval occurrence to executing. At most one caller ever receives claimed=true.
func (d *DB) ClaimPreparedApprovalExecution(ctx context.Context, interactionID string, createdAt, now time.Time) (claimed bool, state string, err error) {
	now = now.UTC()
	err = d.pool.QueryRow(ctx, `
		UPDATE prepared_approvals
		SET state = 'executing', updated_at = $3
		WHERE interaction_id = $1
		  AND created_at = $2
		  AND state = 'pending'
		  AND expires_at > $3
		RETURNING state`,
		interactionID, createdAt.UTC(), now,
	).Scan(&state)
	if err == nil {
		return true, state, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, "", fmt.Errorf("claim prepared approval %s: %w", interactionID, err)
	}
	err = d.pool.QueryRow(ctx, `
		SELECT state FROM prepared_approvals
		WHERE interaction_id = $1 AND created_at = $2`,
		interactionID, createdAt.UTC(),
	).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, "", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("read prepared approval state %s: %w", interactionID, err)
	}
	return false, state, nil
}

// FinishPreparedApproval records a terminal state for a pending or executing occurrence.
// Already-terminal rows are left untouched so late writes cannot overwrite an honest outcome.
func (d *DB) FinishPreparedApproval(ctx context.Context, interactionID string, createdAt time.Time, state string) error {
	switch state {
	case PreparedApprovalCompleted, PreparedApprovalDenied, PreparedApprovalCancelled, PreparedApprovalExpired, PreparedApprovalFailed:
	default:
		return fmt.Errorf("invalid terminal prepared approval state %q", state)
	}
	_, err := d.pool.Exec(ctx, `
		UPDATE prepared_approvals
		SET state = $3, updated_at = now()
		WHERE interaction_id = $1
		  AND created_at = $2
		  AND state IN ('pending', 'executing')`,
		interactionID, createdAt.UTC(), state,
	)
	if err != nil {
		return fmt.Errorf("finish prepared approval %s (%s): %w", interactionID, state, err)
	}
	return nil
}

// ScanPreparedApprovalsByState visits every row currently in state (e.g. 'executing' on startup).
func (d *DB) ScanPreparedApprovalsByState(ctx context.Context, state string, visit func(interactionID string, createdAt, expiresAt time.Time, envelope []byte) error) error {
	rows, err := d.pool.Query(ctx, `
		SELECT interaction_id, created_at, expires_at, envelope
		FROM prepared_approvals
		WHERE state = $1
		ORDER BY created_at ASC, interaction_id ASC`, state)
	if err != nil {
		return fmt.Errorf("scan prepared approvals (%s): %w", state, err)
	}
	type preparedApprovalRow struct {
		id                   string
		createdAt, expiresAt time.Time
		envelope             []byte
	}
	// Read every row and close them before visiting: visit may write to the database, and must not run while this
	// read holds its connection (archguard db-rows-callback).
	var found []preparedApprovalRow
	for rows.Next() {
		var r preparedApprovalRow
		if err := rows.Scan(&r.id, &r.createdAt, &r.expiresAt, &r.envelope); err != nil {
			rows.Close()
			return fmt.Errorf("scan prepared approval row: %w", err)
		}
		found = append(found, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range found {
		if err := visit(r.id, r.createdAt.UTC(), r.expiresAt.UTC(), r.envelope); err != nil {
			return err
		}
	}
	return nil
}
