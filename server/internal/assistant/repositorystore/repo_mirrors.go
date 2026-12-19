package repositorystore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	repository "github.com/nwverse/persona/server/internal/repositorywire"
)

const repoMirrorColumns = `machine_id, repo_id, enabled, auto_sync, manual_only, sync_interval_minutes,
	last_synced_at, last_head_commit, last_default_ref, last_error, disk_bytes,
	consecutive_failures, next_sync_at, updated_at`

func scanRepoMirror(row pgx.Row) (repository.RepoMirrorRecord, error) {
	var r repository.RepoMirrorRecord
	var lastSyncedAt, nextSyncAt *time.Time
	err := row.Scan(
		&r.MachineID, &r.RepoID, &r.Enabled, &r.AutoSync, &r.ManualOnly, &r.SyncIntervalMinutes,
		&lastSyncedAt, &r.LastHeadCommit, &r.LastDefaultRef, &r.LastError, &r.DiskBytes,
		&r.ConsecutiveFailures, &nextSyncAt, &r.UpdatedAt,
	)
	if lastSyncedAt != nil {
		r.LastSyncedAt = *lastSyncedAt
	}
	if nextSyncAt != nil {
		r.NextSyncAt = *nextSyncAt
	}
	return r, err
}

// RepoMirror reads the mirror configuration and sync status for one (machine, repo_id) pair.
// Returns (nil, nil) when the pair has no saved settings.
func (d *Store) RepoMirror(ctx context.Context, machineID, repoID string) (*repository.RepoMirrorRecord, error) {
	rec, err := scanRepoMirror(d.QueryRow(ctx, `SELECT `+repoMirrorColumns+` FROM repo_mirrors WHERE machine_id=$1 AND repo_id=$2`, machineID, repoID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// ListRepoMirrors returns mirror records filtered by optional machineID and/or repoID.
func (d *Store) ListRepoMirrors(ctx context.Context, machineID, repoID string) ([]repository.RepoMirrorRecord, error) {
	return d.listRepoMirrors(ctx, machineID, repoID, 0)
}

func (d *Store) ListStorageRepoMirrors(ctx context.Context, machineID string, limit int) ([]repository.RepoMirrorRecord, error) {
	return d.listRepoMirrors(ctx, machineID, "", limit)
}

func (d *Store) listRepoMirrors(ctx context.Context, machineID, repoID string, limit int) ([]repository.RepoMirrorRecord, error) {
	var clauses []string
	var args []any
	if machineID != "" {
		args = append(args, machineID)
		clauses = append(clauses, "machine_id=$"+itoa(len(args)))
	}
	if repoID != "" {
		args = append(args, repoID)
		clauses = append(clauses, "repo_id=$"+itoa(len(args)))
	}
	query := `SELECT ` + repoMirrorColumns + ` FROM repo_mirrors`
	if len(clauses) > 0 {
		query += ` WHERE ` + strings.Join(clauses, " AND ")
	}
	query += ` ORDER BY machine_id ASC, repo_id ASC`
	if limit > 0 {
		args = append(args, limit)
		query += ` LIMIT $` + itoa(len(args))
	}
	out := []repository.RepoMirrorRecord{}
	err := d.Transaction(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r, err := scanRepoMirror(rows)
			if err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// CreateOnDemandRepoMirror enrolls an unconfigured pair and returns its saved settings.
// An explicit configuration or another enrollment can win the insert race.
func (d *Store) CreateOnDemandRepoMirror(ctx context.Context, machineID, repoID string, policy repository.RepoMirrorDefaultPolicy, now time.Time) (*repository.RepoMirrorRecord, error) {
	if !repository.ValidateMirrorMachineID(machineID) || !repository.ValidateMirrorRepoID(repoID) {
		return nil, repository.Problem("invalid")
	}
	if policy.Mode == repository.RepoMirrorOff {
		return d.RepoMirror(ctx, machineID, repoID)
	}
	autoSync := policy.Mode == repository.RepoMirrorAutoSync
	var nextSyncAt *time.Time
	if autoSync {
		// Let the foreground preparation try the cold sync before the periodic worker can select it.
		next := now.UTC().Add(time.Duration(policy.SyncIntervalMinutes) * time.Minute)
		nextSyncAt = &next
	}
	err := d.Transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO repo_mirrors
			(machine_id, repo_id, enabled, auto_sync, sync_interval_minutes, next_sync_at, updated_at)
			VALUES ($1,$2,TRUE,$3,$4,$5,$6)
			ON CONFLICT (machine_id, repo_id) DO NOTHING`, machineID, repoID, autoSync, policy.SyncIntervalMinutes, nextSyncAt, now.UTC())
		return err
	})
	if err != nil {
		return nil, err
	}
	return d.RepoMirror(ctx, machineID, repoID)
}

// ListDueAutoSyncRepoMirrors returns enabled auto-sync mirrors whose next_sync_at is unset or at/before now.
func (d *Store) ListDueAutoSyncRepoMirrors(ctx context.Context, now time.Time) ([]repository.RepoMirrorRecord, error) {
	out := []repository.RepoMirrorRecord{}
	err := d.Transaction(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+repoMirrorColumns+`
			FROM repo_mirrors
			WHERE enabled = TRUE AND auto_sync = TRUE AND (next_sync_at IS NULL OR next_sync_at <= $1)
			ORDER BY COALESCE(next_sync_at, updated_at) ASC`, now.UTC())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r, err := scanRepoMirror(rows)
			if err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// UpsertRepoMirrorConfig saves per-(machine, repo_id) mirror preferences while preserving prior sync observations.
func (d *Store) UpsertRepoMirrorConfig(ctx context.Context, cfg repository.RepoMirrorRecord) (repository.RepoMirrorRecord, error) {
	if !repository.ValidateMirrorMachineID(cfg.MachineID.String()) || !repository.ValidateMirrorRepoID(string(cfg.RepoID)) {
		return repository.RepoMirrorRecord{}, repository.Problem("invalid")
	}
	in, err := (repository.RepoMirrorConfigInput{
		Enabled: cfg.Enabled, AutoSync: cfg.AutoSync, ManualOnly: cfg.ManualOnly, SyncIntervalMinutes: cfg.SyncIntervalMinutes,
	}).Normalized()
	if err != nil {
		return repository.RepoMirrorRecord{}, err
	}
	now := cfg.UpdatedAt.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var out repository.RepoMirrorRecord
	err = d.Transaction(ctx, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `INSERT INTO repo_mirrors
			(machine_id, repo_id, enabled, auto_sync, manual_only, sync_interval_minutes, next_sync_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT (machine_id, repo_id) DO UPDATE SET
				enabled = EXCLUDED.enabled,
				auto_sync = EXCLUDED.auto_sync,
				manual_only = EXCLUDED.manual_only,
				sync_interval_minutes = EXCLUDED.sync_interval_minutes,
				next_sync_at = EXCLUDED.next_sync_at,
				consecutive_failures = CASE WHEN EXCLUDED.auto_sync = FALSE OR EXCLUDED.enabled = FALSE THEN 0 ELSE repo_mirrors.consecutive_failures END,
				updated_at = GREATEST(EXCLUDED.updated_at, repo_mirrors.updated_at + interval '1 microsecond')
			RETURNING `+repoMirrorColumns,
			cfg.MachineID, cfg.RepoID, cfg.Enabled, cfg.AutoSync, cfg.ManualOnly, in.SyncIntervalMinutes, nullableRepoMirrorTime(cfg.NextSyncAt), now)
		var scanErr error
		out, scanErr = scanRepoMirror(row)
		return scanErr
	})
	return out, err
}

// SaveRepoMirrorSyncResult writes an observation only while the selected mirror
// row is still enabled and at the version observed before the Node call.
func (d *Store) SaveRepoMirrorSyncResult(ctx context.Context, machineID, repoID string, res repository.RepoMirrorSyncUpdate) error {
	now := res.UpdatedAt.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE repo_mirrors SET
			last_synced_at = COALESCE($3, last_synced_at),
			last_head_commit = CASE WHEN $4 <> '' THEN $4 ELSE last_head_commit END,
			last_default_ref = CASE WHEN $5 <> '' THEN $5 ELSE last_default_ref END,
			last_error = $6,
			disk_bytes = CASE WHEN $7 THEN $8 ELSE disk_bytes END,
			consecutive_failures = $9,
			next_sync_at = $10,
			updated_at = GREATEST($11, updated_at + interval '1 microsecond')
			WHERE machine_id = $1 AND repo_id = $2 AND enabled = TRUE AND updated_at = $12`,
			machineID, repoID, res.LastSyncedAt, res.LastHeadCommit, res.LastDefaultRef,
			res.LastError, res.HasDiskBytes, res.DiskBytes, res.ConsecutiveFailures, res.NextSyncAt, now, res.ExpectedUpdatedAt)
		return err
	})
}

// DisableRepoMirror keeps an opt-out after a confirmed removal and clears all
// observations of the deleted cache. An unconfigured pair gets the same opt-out.
func (d *Store) DisableRepoMirror(ctx context.Context, machineID, repoID string, now time.Time) error {
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO repo_mirrors (machine_id, repo_id, updated_at)
			VALUES ($1,$2,$3)
			ON CONFLICT (machine_id, repo_id) DO UPDATE SET
				enabled = FALSE, auto_sync = FALSE, manual_only = FALSE,
				last_synced_at = NULL, last_head_commit = '', last_default_ref = '', last_error = '',
				disk_bytes = 0, consecutive_failures = 0, next_sync_at = NULL,
				updated_at = GREATEST(EXCLUDED.updated_at, repo_mirrors.updated_at + interval '1 microsecond')`, machineID, repoID, now.UTC())
		return err
	})
}

// DeleteRepoMirror deletes the persisted mirror configuration and status for (machine_id, repo_id).
func (d *Store) DeleteRepoMirror(ctx context.Context, machineID, repoID string) error {
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM repo_mirrors WHERE machine_id=$1 AND repo_id=$2`, machineID, repoID)
		return err
	})
}

func nullableRepoMirrorTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func itoa(n int) string {
	switch n {
	case 1:
		return "1"
	case 2:
		return "2"
	default:
		return "3"
	}
}
