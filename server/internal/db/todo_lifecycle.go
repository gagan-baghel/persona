package db

import (
	"context"
	"time"
)

// Observation states stored in todos.lifecycle_state. These are deliberately separate from the FSM lifecycle and
// close_reason columns: an observed item stays open until an existing decision, answer or owner action closes it.
const (
	ItemLifecycleActive           = "active"
	ItemLifecycleNeedsRecheck     = "needs_recheck"
	ItemLifecycleExpired          = "expired"
	ItemLifecycleRecipientInvalid = "recipient_invalid"
)

const (
	// ItemLifecycleBatchMax bounds one sweep's writes.
	ItemLifecycleBatchMax = 20
	// itemLifecycleClaimLease is a review_at lease. A worker that crashes leaves the row unclaimed only for this long.
	itemLifecycleClaimLease = 5 * time.Minute
)

// TodoLifecycleClaim is a row whose review_at was advanced as a short claim lease. PreviousReviewAt tells the worker
// which clock made it due (nil when only expires_at did); ReviewAt is the compare-and-set value for finishing it.
type TodoLifecycleClaim struct {
	TodoRow
	PreviousReviewAt *time.Time
}

// ClaimDueLifecycleTodos atomically leases up to limit open rows with a due review, a not-yet-observed expiry, or
// no review clock at all (to-dos inserted through a path that bypassed the creation defaults, e.g. the personal-to-do
// delegate's CreateTodoTx). The claim stamps last_reviewed_at so an expiry-only row does not remain selectable while
// its review is running; a crash retries through the review_at lease after five minutes. FOR UPDATE SKIP LOCKED
// and the review_at CAS in UpdateTodoLifecycle keep concurrent managers and repeated sweeps from processing the
// same round twice.
func (d *DB) ClaimDueLifecycleTodos(ctx context.Context, now time.Time, limit int) ([]TodoLifecycleClaim, error) {
	if limit <= 0 || limit > ItemLifecycleBatchMax {
		limit = ItemLifecycleBatchMax
	}
	dueAt := `LEAST(COALESCE(review_at, 'infinity'), COALESCE(expires_at, 'infinity'))`
	rows, err := d.pool.Query(ctx, `WITH due AS (
		SELECT id, review_at FROM todos
		WHERE done_at IS NULL AND (
			review_at IS NULL OR review_at <= $1 OR (
				expires_at <= $1 AND (last_reviewed_at IS NULL OR last_reviewed_at < expires_at)
			)
		)
		ORDER BY `+dueAt+`
		LIMIT $2
		FOR UPDATE SKIP LOCKED
	), claimed AS (
		UPDATE todos t SET review_at = $1 + make_interval(secs => $3), last_reviewed_at = $1
		FROM due WHERE t.id = due.id
		RETURNING t.*, due.review_at AS previous_review_at
	)
	SELECT `+todoColumns+`, previous_review_at FROM claimed`, now, limit, itemLifecycleClaimLease.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TodoLifecycleClaim
	for rows.Next() {
		var claim TodoLifecycleClaim
		if err := rows.Scan(append(todoDest(&claim.TodoRow), &claim.PreviousReviewAt)...); err != nil {
			return nil, err
		}
		out = append(out, claim)
	}
	return out, rows.Err()
}

// TodoLifecycleUpdate is the result of one completed review. ExpiresAt is written as read by the claimant so callers
// can preserve it or deliberately clear it; updated_at is not touched because this is observation bookkeeping.
type TodoLifecycleUpdate struct {
	ReviewAt          time.Time
	ExpiresAt         *time.Time
	ReviewIntervalSec int
	LifecycleState    string
	LastReviewedAt    time.Time
}

// UpdateTodoLifecycle finishes a claimed round only while review_at still holds this worker's lease and the todo is
// open. ReviewCount advances once per successful completion. False means another writer, a close or a reopen won;
// callers must not apply side effects for that round.
func (d *DB) UpdateTodoLifecycle(ctx context.Context, id string, claimedReviewAt time.Time, u TodoLifecycleUpdate) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE todos SET review_at = $3, expires_at = $4, review_interval_sec = $5,
		lifecycle_state = $6, last_reviewed_at = $7, review_count = review_count + 1
		WHERE id = $1 AND review_at = $2 AND done_at IS NULL`,
		id, claimedReviewAt, u.ReviewAt, u.ExpiresAt, u.ReviewIntervalSec, u.LifecycleState, u.LastReviewedAt)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// TodoLifecycleColumns is the lightweight projection the overview digest uses (B4): only the lifecycle
// observation columns of open rows, so the read does not pull full history or image metadata.
type TodoLifecycleColumns struct {
	ID             string
	LifecycleState string
	ExpiresAt      *time.Time
	ReviewAt       *time.Time
	LastReviewedAt *time.Time
}

// ListOpenTodoLifecycle returns the lifecycle columns of every not-done todo, ordered by id for deterministic
// wiring. Closed rows are excluded because the digest's cluster age/lifecycle distributions count open items.
func (d *DB) ListOpenTodoLifecycle(ctx context.Context) ([]TodoLifecycleColumns, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, COALESCE(lifecycle_state, ''), expires_at, review_at, last_reviewed_at
		FROM todos WHERE done_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TodoLifecycleColumns
	for rows.Next() {
		var r TodoLifecycleColumns
		if err := rows.Scan(&r.ID, &r.LifecycleState, &r.ExpiresAt, &r.ReviewAt, &r.LastReviewedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListAgedLifecycleAskTodos returns question-to-do rows already marked for a stale-decision briefing. It is a read
// projection for the existing briefing, not a push and not a close operation.
func (d *DB) ListAgedLifecycleAskTodos(ctx context.Context) ([]TodoRow, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+todoColumns+` FROM todos
		WHERE done_at IS NULL AND id LIKE 'todo\_ask\_%' ESCAPE '\'
		  AND lifecycle_state = ANY($1)
		ORDER BY COALESCE(last_reviewed_at, created_at), id
		LIMIT 20`, []string{ItemLifecycleNeedsRecheck, ItemLifecycleExpired})
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TodoRow
	for rows.Next() {
		var row TodoRow
		if err := rows.Scan(todoDest(&row)...); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
