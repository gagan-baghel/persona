package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	SettingChangeApplied  = "applied"
	SettingChangeFailed   = "failed"
	SettingChangeReverted = "reverted"

	SettingActorUser       = "user"
	SettingActorAssistant  = "assistant"
	SettingActorAutonomous = "autonomous"
)

var (
	ErrSettingChangeNotFound         = errors.New("setting change not found")
	ErrSettingChangeNotRevertible    = errors.New("setting change is not revertible")
	ErrSettingChangeRevertInProgress = errors.New("setting change revert is already in progress")
)

// SettingChangeItem is one immutable proposal/result row plus revert metadata.
// Restore and source fields stay internal to the manager API.
type SettingChangeItem struct {
	ID            string          `json:"id"`
	BatchID       string          `json:"batch_id"`
	InteractionID string          `json:"interaction_id"`
	CreatedAt     time.Time       `json:"created_at"`
	Actor         string          `json:"actor"`
	Scope         string          `json:"scope"`
	Key           string          `json:"key"`
	Title         string          `json:"title"`
	Before        json.RawMessage `json:"before"`
	After         json.RawMessage `json:"after"`
	Status        string          `json:"status"`
	Revertible    bool            `json:"revertible"`
	RevertedAt    *time.Time      `json:"reverted_at"`
	Error         *string         `json:"error"`

	Restore          json.RawMessage `json:"-"`
	ExpectedRevision *int64          `json:"-"`
	ProposalID       string          `json:"-"`
	MachineID        string          `json:"-"`
	SourceSessionID  string          `json:"-"`
	ActorDevice      string          `json:"-"`
	RevertedBy       string          `json:"-"`
	RevertOfID       string          `json:"-"`
	RevertClaimedAt  *time.Time      `json:"-"`
	AppliedAt        *time.Time      `json:"-"`
}

const settingChangeColumns = `id, batch_id, interaction_id, proposal_id, machine_id, source_session_id, actor_device,
	actor, scope, key, title, COALESCE(before_json, 'null'::jsonb), COALESCE(after_json, 'null'::jsonb),
	COALESCE(restore_json, '{}'::jsonb), expected_revision, status, revertible, reverted_at,
	reverted_by, revert_of_id, revert_claimed_at, error, created_at, applied_at`

type settingChangeRow interface {
	Scan(dest ...any) error
}

func scanSettingChange(row settingChangeRow) (*SettingChangeItem, error) {
	var (
		item       SettingChangeItem
		before     []byte
		after      []byte
		restore    []byte
		revision   pgtype.Int8
		revertedAt pgtype.Timestamptz
		claimedAt  pgtype.Timestamptz
		appliedAt  pgtype.Timestamptz
		errText    pgtype.Text
	)
	err := row.Scan(
		&item.ID, &item.BatchID, &item.InteractionID, &item.ProposalID, &item.MachineID,
		&item.SourceSessionID, &item.ActorDevice, &item.Actor, &item.Scope, &item.Key, &item.Title,
		&before, &after, &restore, &revision, &item.Status, &item.Revertible, &revertedAt,
		&item.RevertedBy, &item.RevertOfID, &claimedAt, &errText, &item.CreatedAt, &appliedAt,
	)
	if err != nil {
		return nil, err
	}
	item.Before = append(json.RawMessage(nil), before...)
	item.After = append(json.RawMessage(nil), after...)
	item.Restore = append(json.RawMessage(nil), restore...)
	if revision.Valid {
		v := revision.Int64
		item.ExpectedRevision = &v
	}
	if revertedAt.Valid {
		t := revertedAt.Time
		item.RevertedAt = &t
	}
	if claimedAt.Valid {
		t := claimedAt.Time
		item.RevertClaimedAt = &t
	}
	if appliedAt.Valid {
		t := appliedAt.Time
		item.AppliedAt = &t
	}
	if errText.Valid {
		v := errText.String
		item.Error = &v
	}
	return &item, nil
}

func settingJSONArg(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return raw
}

func insertSettingChange(ctx context.Context, q execer, item SettingChangeItem) error {
	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now().UTC()
	}
	if item.Actor == "" {
		item.Actor = SettingActorUser
	}
	if item.Scope == "" {
		item.Scope = "manager"
	}
	restore := item.Restore
	if len(restore) == 0 {
		restore = json.RawMessage(`{}`)
	}
	var revisionArg, revertedAtArg, errorArg, appliedAtArg any
	if item.ExpectedRevision != nil {
		revisionArg = *item.ExpectedRevision
	}
	if item.RevertedAt != nil {
		revertedAtArg = *item.RevertedAt
	}
	if item.Error != nil {
		errorArg = *item.Error
	}
	if item.AppliedAt != nil {
		appliedAtArg = *item.AppliedAt
	}
	_, err := q.Exec(ctx, `INSERT INTO setting_change_items (
		id, batch_id, interaction_id, proposal_id, machine_id, source_session_id, actor_device,
		actor, scope, key, title, before_json, after_json, restore_json, expected_revision,
		status, revertible, reverted_at, reverted_by, revert_of_id, error, created_at, applied_at
	) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13::jsonb,$14::jsonb,$15,
		$16,$17,$18,$19,$20,$21,$22,$23
	)`,
		item.ID, item.BatchID, item.InteractionID, item.ProposalID, item.MachineID,
		item.SourceSessionID, item.ActorDevice, item.Actor, item.Scope, item.Key, item.Title,
		settingJSONArg(item.Before), settingJSONArg(item.After), settingJSONArg(restore), revisionArg,
		item.Status, item.Revertible, revertedAtArg, item.RevertedBy, item.RevertOfID, errorArg,
		item.CreatedAt, appliedAtArg,
	)
	return err
}

// InsertSettingChange stores one item. IDs are generated by the assistant so a
// batch can record outcomes without a second ID round-trip.
func (d *DB) InsertSettingChange(ctx context.Context, item SettingChangeItem) error {
	return insertSettingChange(ctx, d.pool, item)
}

// SettingChange reads one item by its public ID.
func (d *DB) SettingChange(ctx context.Context, id string) (*SettingChangeItem, error) {
	row := d.pool.QueryRow(ctx, `SELECT `+settingChangeColumns+` FROM setting_change_items WHERE id = $1`, id)
	item, err := scanSettingChange(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrSettingChangeNotFound
	}
	return item, err
}

// ListSettingChanges returns newest-first rows. beforeAt/beforeID form the
// exclusive keyset cursor; limit is capped by the caller.
func (d *DB) ListSettingChanges(ctx context.Context, limit int, beforeAt *time.Time, beforeID string) ([]SettingChangeItem, bool, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.pool.Query(ctx, `SELECT `+settingChangeColumns+` FROM setting_change_items
		WHERE ($1::timestamptz IS NULL OR created_at < $1 OR (created_at = $1 AND id < $2))
		ORDER BY created_at DESC, id DESC
		LIMIT $3`, beforeAt, beforeID, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	items := make([]SettingChangeItem, 0, limit)
	for rows.Next() {
		item, scanErr := scanSettingChange(rows)
		if scanErr != nil {
			return nil, false, scanErr
		}
		items = append(items, *item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return items, hasMore, nil
}

// ClaimSettingChangeRevert atomically serializes reverts across manager
// processes. alreadyReverted is the idempotent repeated-revert result.
func (d *DB) ClaimSettingChangeRevert(ctx context.Context, id string, now time.Time) (item *SettingChangeItem, alreadyReverted bool, err error) {
	row := d.pool.QueryRow(ctx, `UPDATE setting_change_items
		SET revert_claimed_at = $2
		WHERE id = $1 AND status = 'applied' AND reverted_at IS NULL
		  AND revertible AND revert_claimed_at IS NULL
		RETURNING `+settingChangeColumns, id, now)
	item, err = scanSettingChange(row)
	if err == nil {
		return item, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}
	current, getErr := d.SettingChange(ctx, id)
	if getErr != nil {
		return nil, false, getErr
	}
	if current.Status == SettingChangeReverted && current.RevertedAt != nil {
		return current, true, nil
	}
	if current.RevertClaimedAt != nil {
		return nil, false, ErrSettingChangeRevertInProgress
	}
	return nil, false, ErrSettingChangeNotRevertible
}

// ReleaseSettingChangeRevert clears a claim after a failed restore attempt.
func (d *DB) ReleaseSettingChangeRevert(ctx context.Context, id string) error {
	_, err := d.pool.Exec(ctx, `UPDATE setting_change_items
		SET revert_claimed_at = NULL WHERE id = $1 AND status = 'applied'`, id)
	return err
}

// CompleteSettingChangeRevert inserts the reversal audit row and marks the
// original reverted in one transaction.
func (d *DB) CompleteSettingChangeRevert(ctx context.Context, id string, audit SettingChangeItem, now time.Time) (*SettingChangeItem, error) {
	var result *SettingChangeItem
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := insertSettingChange(ctx, tx, audit); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE setting_change_items
			SET status = 'reverted', reverted_at = $2, reverted_by = $3,
			    revert_claimed_at = NULL, error = NULL
			WHERE id = $1 AND status = 'applied' AND reverted_at IS NULL`,
			id, now, audit.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrSettingChangeNotRevertible
		}
		row := tx.QueryRow(ctx, `SELECT `+settingChangeColumns+` FROM setting_change_items WHERE id = $1`, id)
		result, err = scanSettingChange(row)
		return err
	})
	return result, err
}
