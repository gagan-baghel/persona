package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ExtensionScheduleKey identifies one declared extension job: the extension's id and the
// contribution point's id (migrations/manager/20261204113040_extension_schedules.sql, #13402).
type ExtensionScheduleKey struct {
	Extension    string
	Contribution string
}

// ExtensionScheduleRow is one extension_schedules row. The nullable schedule and lease
// timestamps are the zero time when the column is NULL. Runs is the newest-first list of
// closed run records as json.RawMessage, at most 20 entries.
type ExtensionScheduleRow struct {
	ExtensionScheduleKey
	InstalledAt time.Time
	Trigger     string
	NextDue     time.Time
	PausedAt    time.Time
	RunID       string
	RunDue      time.Time
	Attempt     int
	LeaseToken  string
	LeaseUntil  time.Time
	StartedAt   time.Time
	Runs        json.RawMessage
}

// ExtensionScheduleClaim is the planner's decision for one locked row. Dispatch says whether
// the claim takes a fenced lease for a new run; the other fields are the open occurrence and
// the closed records to prepend to the history.
type ExtensionScheduleClaim struct {
	Dispatch bool
	RunID    string
	RunDue   time.Time
	Attempt  int
	NextDue  time.Time
	Closed   []json.RawMessage
}

// extensionScheduleRunKeep is the number of closed run records each row retains, newest first.
const extensionScheduleRunKeep = 20

const extensionScheduleCols = `extension, contribution, installed_at, trigger, next_due, paused_at,
	run_id, run_due, attempt, lease_token, lease_until, started_at, runs`

// scanExtensionScheduleRow reads a row of extension_schedules. Nullable timestamptz columns
// are scanned through pointers so a NULL becomes the zero time rather than a scan error.
func scanExtensionScheduleRow(row pgx.Row) (ExtensionScheduleRow, error) {
	var r ExtensionScheduleRow
	var nextDue, pausedAt, runDue, leaseUntil, startedAt *time.Time
	if err := row.Scan(
		&r.Extension, &r.Contribution, &r.InstalledAt, &r.Trigger,
		&nextDue, &pausedAt,
		&r.RunID, &runDue, &r.Attempt, &r.LeaseToken, &leaseUntil, &startedAt,
		&r.Runs,
	); err != nil {
		return ExtensionScheduleRow{}, err
	}
	r.NextDue = scheduleTimeValue(nextDue)
	r.PausedAt = scheduleTimeValue(pausedAt)
	r.RunDue = scheduleTimeValue(runDue)
	r.LeaseUntil = scheduleTimeValue(leaseUntil)
	r.StartedAt = scheduleTimeValue(startedAt)
	return r, nil
}

func scheduleTimeValue(p *time.Time) time.Time {
	if p == nil {
		return time.Time{}
	}
	return *p
}

// nullableScheduleTime passes a zero time as SQL NULL.
func nullableScheduleTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// ExtensionSchedules lists extension job rows. With extension empty it returns every row,
// ordered by extension and contribution; otherwise only that extension's rows.
func (d *DB) ExtensionSchedules(ctx context.Context, extension string) ([]ExtensionScheduleRow, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if extension == "" {
		rows, err = d.pool.Query(ctx, `SELECT `+extensionScheduleCols+`
			FROM extension_schedules ORDER BY extension, contribution`)
	} else {
		rows, err = d.pool.Query(ctx, `SELECT `+extensionScheduleCols+`
			FROM extension_schedules WHERE extension = $1 ORDER BY extension, contribution`, extension)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ExtensionScheduleRow, 0)
	for rows.Next() {
		r, err := scanExtensionScheduleRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ArmExtensionSchedule inserts the row for a job or reconciles an existing one. It sets
// installed_at, trigger and next_due and clears the pause mark. A changed installed_at (a
// reinstall) empties the run history. A lease that is still live is left untouched so the
// running occurrence can finish; a stale or absent lease clears the open occurrence and the
// lease fields. updated_at moves to the database clock.
func (d *DB) ArmExtensionSchedule(ctx context.Context, row ExtensionScheduleRow) error {
	_, err := d.pool.Exec(ctx, `
INSERT INTO extension_schedules (
	extension, contribution, installed_at, trigger, next_due, paused_at,
	run_id, run_due, attempt, lease_token, lease_until, started_at, runs, updated_at)
VALUES ($1, $2, $3, $4, $5, NULL,
	'', NULL, 0, '', NULL, NULL, '[]'::jsonb, now())
ON CONFLICT (extension, contribution) DO UPDATE SET
	installed_at = EXCLUDED.installed_at,
	trigger = EXCLUDED.trigger,
	next_due = EXCLUDED.next_due,
	paused_at = NULL,
	updated_at = now(),
	runs = CASE WHEN extension_schedules.installed_at <> EXCLUDED.installed_at
	            THEN '[]'::jsonb ELSE extension_schedules.runs END,
	run_id = CASE WHEN extension_schedules.lease_until IS NULL
	                   OR extension_schedules.lease_until <= now()
	              THEN '' ELSE extension_schedules.run_id END,
	run_due = CASE WHEN extension_schedules.lease_until IS NULL
	                    OR extension_schedules.lease_until <= now()
	               THEN NULL ELSE extension_schedules.run_due END,
	attempt = CASE WHEN extension_schedules.lease_until IS NULL
	                    OR extension_schedules.lease_until <= now()
	               THEN 0 ELSE extension_schedules.attempt END,
	lease_token = CASE WHEN extension_schedules.lease_until IS NULL
	                        OR extension_schedules.lease_until <= now()
	                   THEN '' ELSE extension_schedules.lease_token END,
	lease_until = CASE WHEN extension_schedules.lease_until IS NULL
	                        OR extension_schedules.lease_until <= now()
	                   THEN NULL ELSE extension_schedules.lease_until END,
	started_at = CASE WHEN extension_schedules.lease_until IS NULL
	                        OR extension_schedules.lease_until <= now()
	                   THEN NULL ELSE extension_schedules.started_at END`,
		row.Extension, row.Contribution, row.InstalledAt, row.Trigger, nullableScheduleTime(row.NextDue))
	return err
}

// PauseExtensionSchedule marks the job paused at at and clears its next due time. It only
// acts on a row that is not already paused, so a repeated reconcile keeps the first pause
// time. Nothing else on the row changes.
func (d *DB) PauseExtensionSchedule(ctx context.Context, key ExtensionScheduleKey, at time.Time) error {
	_, err := d.pool.Exec(ctx, `
UPDATE extension_schedules SET paused_at = $3, next_due = NULL
WHERE extension = $1 AND contribution = $2 AND paused_at IS NULL`,
		key.Extension, key.Contribution, at)
	return err
}

// ClaimExtensionSchedule is the scheduler's fenced claim. In one transaction it reads the
// database clock, locks the key's row, and refuses (returning false with no error) when the
// row is missing, paused or its lease is still live. The caller's decide plans the occurrence
// against the database now and the locked row; a false decision rolls the transaction back.
// A true decision writes the open occurrence and prepends the closed records to the history
// (newest first, capped at 20, the prepend done in Go on the locked value). When the claim
// dispatches it takes the lease with token for lease on the database clock and clears
// started_at so StartExtensionScheduleRun stamps the run; otherwise it releases any lease
// fields. The returned row is the committed row and the bool is claim.Dispatch.
func (d *DB) ClaimExtensionSchedule(ctx context.Context, key ExtensionScheduleKey, token string, lease time.Duration,
	decide func(now time.Time, row ExtensionScheduleRow) (ExtensionScheduleClaim, bool)) (ExtensionScheduleRow, bool, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return ExtensionScheduleRow{}, false, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT now()`).Scan(&now); err != nil {
		return ExtensionScheduleRow{}, false, err
	}
	row, err := scanExtensionScheduleRow(tx.QueryRow(ctx, `SELECT `+extensionScheduleCols+`
		FROM extension_schedules WHERE extension = $1 AND contribution = $2 FOR UPDATE`,
		key.Extension, key.Contribution))
	if errors.Is(err, pgx.ErrNoRows) {
		return ExtensionScheduleRow{}, false, nil
	}
	if err != nil {
		return ExtensionScheduleRow{}, false, err
	}
	if !row.PausedAt.IsZero() || (!row.LeaseUntil.IsZero() && row.LeaseUntil.After(now)) {
		return ExtensionScheduleRow{}, false, nil
	}

	claim, ok := decide(now, row)
	if !ok {
		return ExtensionScheduleRow{}, false, nil
	}

	var stored []json.RawMessage
	if err := json.Unmarshal(row.Runs, &stored); err != nil {
		return ExtensionScheduleRow{}, false, err
	}
	runs := make([]json.RawMessage, 0, len(claim.Closed)+len(stored))
	runs = append(runs, claim.Closed...)
	runs = append(runs, stored...)
	if len(runs) > extensionScheduleRunKeep {
		runs = runs[:extensionScheduleRunKeep]
	}
	runsJSON, err := json.Marshal(runs)
	if err != nil {
		return ExtensionScheduleRow{}, false, err
	}

	leaseToken := ""
	var leaseUntil, startedAt any
	if claim.Dispatch {
		leaseToken = token
		leaseUntil = now.Add(lease)
		startedAt = nil
	} else {
		leaseUntil = nil
		// A non-dispatch claim closes/plans without a new run: the old started_at is not
		// part of the claim's write set, so write the locked value back unchanged.
		startedAt = nullableScheduleTime(row.StartedAt)
	}
	if _, err := tx.Exec(ctx, `
UPDATE extension_schedules SET
	run_id = $3,
	run_due = $4,
	attempt = $5,
	next_due = $6,
	runs = $7::jsonb,
	lease_token = $8,
	lease_until = $9,
	started_at = $10
WHERE extension = $1 AND contribution = $2`,
		key.Extension, key.Contribution,
		claim.RunID, nullableScheduleTime(claim.RunDue), claim.Attempt, nullableScheduleTime(claim.NextDue),
		runsJSON, leaseToken, leaseUntil, startedAt); err != nil {
		return ExtensionScheduleRow{}, false, err
	}

	updated, err := scanExtensionScheduleRow(tx.QueryRow(ctx, `SELECT `+extensionScheduleCols+`
		FROM extension_schedules WHERE extension = $1 AND contribution = $2`,
		key.Extension, key.Contribution))
	if err != nil {
		return ExtensionScheduleRow{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ExtensionScheduleRow{}, false, err
	}
	committed = true
	return updated, claim.Dispatch, nil
}

// StartExtensionScheduleRun stamps started_at for the run holding token. It authorizes the call only when the token
// still owns the row, the row is not paused and the lease is LIVE ON THE DATABASE CLOCK (`lease_until > now()`): an
// expired but not yet reclaimed lease must not authorize schedule.run, otherwise the stale dispatcher could call while
// a replacement scheduler reclaims the row and dispatches the same occurrence (#23098 round-3 finding B1). It returns
// the remaining lease measured on that same database clock so the runner can bound the call deadline before the lease
// ends. A row with no matching live fence (missing, wrong/empty token, paused or expired lease) yields
// (0, false, nil); a store error is returned.
func (d *DB) StartExtensionScheduleRun(ctx context.Context, key ExtensionScheduleKey, token string, at time.Time) (time.Duration, bool, error) {
	var remainingMS int64
	err := d.pool.QueryRow(ctx, `
UPDATE extension_schedules SET started_at = $4
WHERE extension = $1 AND contribution = $2 AND lease_token = $3 AND $3 <> ''
  AND paused_at IS NULL AND lease_until > now()
RETURNING (EXTRACT(EPOCH FROM (lease_until - now())) * 1000)::bigint`,
		key.Extension, key.Contribution, token, at).Scan(&remainingMS)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return time.Duration(remainingMS) * time.Millisecond, true, nil
}

// FinishExtensionScheduleRun closes the run fenced by token. The row is locked only when its
// lease_token equals the non-empty token, so a late finish from a replaced manager changes
// nothing and returns false. The record is prepended to the history and capped at 20; the
// lease and started_at are cleared. With a zero retryAt the occurrence is closed (run id, due
// and attempt cleared); otherwise the occurrence stays open and next_due becomes retryAt. A
// paused row never keeps a retry open: the pause transition owns the job and re-arming always
// starts from now through Arm, so a finish racing a synchronous off-transition closes the
// occurrence even when the dispatcher planned a durable retry (#23098 round-3 finding B2/I5).
func (d *DB) FinishExtensionScheduleRun(ctx context.Context, key ExtensionScheduleKey, token string,
	record json.RawMessage, retryAt time.Time) (bool, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	row, err := scanExtensionScheduleRow(tx.QueryRow(ctx, `SELECT `+extensionScheduleCols+`
		FROM extension_schedules
		WHERE extension = $1 AND contribution = $2 AND lease_token = $3 AND $3 <> ''
		FOR UPDATE`, key.Extension, key.Contribution, token))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !row.PausedAt.IsZero() {
		retryAt = time.Time{}
	}

	var stored []json.RawMessage
	if err := json.Unmarshal(row.Runs, &stored); err != nil {
		return false, err
	}
	runs := make([]json.RawMessage, 0, len(stored)+1)
	runs = append(runs, record)
	runs = append(runs, stored...)
	if len(runs) > extensionScheduleRunKeep {
		runs = runs[:extensionScheduleRunKeep]
	}
	runsJSON, err := json.Marshal(runs)
	if err != nil {
		return false, err
	}

	if retryAt.IsZero() {
		_, err = tx.Exec(ctx, `
UPDATE extension_schedules SET
	runs = $2::jsonb,
	lease_token = '', lease_until = NULL, started_at = NULL,
	run_id = '', run_due = NULL, attempt = 0
WHERE extension = $1 AND contribution = $3 AND lease_token = $4 AND $4 <> ''`,
			key.Extension, runsJSON, key.Contribution, token)
	} else {
		_, err = tx.Exec(ctx, `
UPDATE extension_schedules SET
	runs = $2::jsonb,
	lease_token = '', lease_until = NULL, started_at = NULL,
	next_due = $4
WHERE extension = $1 AND contribution = $3 AND lease_token = $5 AND $5 <> ''`,
			key.Extension, runsJSON, key.Contribution, retryAt, token)
	}
	if err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	committed = true
	return true, nil
}

// DeleteExtensionSchedules removes every schedule row of one extension (uninstall or rename).
func (d *DB) DeleteExtensionSchedules(ctx context.Context, extension string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM extension_schedules WHERE extension = $1`, extension)
	return err
}
