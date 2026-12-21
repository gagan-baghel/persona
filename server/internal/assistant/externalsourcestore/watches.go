package externalsourcestore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

var ErrWatchNotFound = errors.New("external watch rule not found")

const watchSelectColumns = `
	id, title, external_ref, pre_filter, on_match, one_shot, status,
	instruction, machine_id, session_id, new_conversation, space,
	trigger_count, last_triggered_at, created_at, updated_at, ack_text`

func scanWatch(row pgx.Row) (assistantwire.ExternalWatch, error) {
	var out assistantwire.ExternalWatch
	var lastAt *time.Time
	err := row.Scan(
		&out.ID, &out.Title, &out.ExternalRef, &out.PreFilter, &out.OnMatch, &out.OneShot, &out.Status,
		&out.Instruction, &out.MachineID, &out.SessionID, &out.NewConversation, &out.Space,
		&out.TriggerCount, &lastAt, &out.CreatedAt, &out.UpdatedAt, &out.AckText,
	)
	if lastAt != nil {
		out.LastTriggeredAt = lastAt.UTC()
	}
	return out, err
}

func watchBindingPolicy(filter assistantwire.ExternalPreFilter, active bool) assistantwire.ExternalPolicy {
	mode := assistantwire.ExternalForwardMode("off")
	if active {
		mode = "realtime"
	}
	return assistantwire.ExternalPolicy{Mode: &mode, PreFilter: &filter}
}

// CreateExternalWatch inserts a new active watch rule and its paired watch-target external binding atomically.
func (s *Store) CreateExternalWatch(ctx context.Context, id assistantwire.ExternalWatchID, in assistantwire.ExternalWatchInput, now time.Time) (assistantwire.ExternalWatch, error) {
	var out assistantwire.ExternalWatch
	now = now.UTC()
	err := s.database.Transaction(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = scanWatch(tx.QueryRow(ctx, `
			INSERT INTO assistant_external_watches (
				id, title, external_ref, pre_filter, on_match, one_shot, status,
				instruction, machine_id, session_id, new_conversation, space, created_at, updated_at, ack_text
			) VALUES ($1, $2, $3, $4, $5, $6, 'active', $7, $8, $9, $10, $11, $12, $12, $13)
			RETURNING `+watchSelectColumns,
			id, in.Title, in.ExternalRef, in.PreFilter, in.OnMatch, in.OneShot,
			in.Instruction, in.MachineID, in.SessionID, in.NewConversation, in.Space, now, in.AckText))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO assistant_external_bindings (external_ref, target_kind, target_id, policy)
			VALUES ($1, $2, $3, $4)`,
			in.ExternalRef, assistantwire.ExternalTargetWatch, assistantwire.ExternalTargetID(id),
			watchBindingPolicy(in.PreFilter, true))
		return bindingError(err)
	})
	return out, err
}

// ExternalWatch reads one persisted watch rule by ID.
func (s *Store) ExternalWatch(ctx context.Context, id assistantwire.ExternalWatchID) (assistantwire.ExternalWatch, bool, error) {
	var out assistantwire.ExternalWatch
	var found bool
	err := db.ReadSnapshot(ctx, s.database, func(tx pgx.Tx) error {
		var err error
		out, err = scanWatch(tx.QueryRow(ctx, `SELECT `+watchSelectColumns+` FROM assistant_external_watches WHERE id = $1`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		return nil
	})
	return out, found, err
}

// ListExternalWatches returns watch rules for the requested space ("" for default non-space chats) and optional status.
func (s *Store) ListExternalWatches(ctx context.Context, space string, status assistantwire.ExternalWatchStatus) ([]assistantwire.ExternalWatch, error) {
	list := []assistantwire.ExternalWatch{}
	err := db.ReadSnapshot(ctx, s.database, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+watchSelectColumns+`
			FROM assistant_external_watches
			WHERE space = $1 AND ($2 = '' OR status = $2)
			ORDER BY (status = 'active') DESC, updated_at DESC, id`, space, status)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			row, err := scanWatch(rows)
			if err != nil {
				return err
			}
			list = append(list, row)
		}
		return rows.Err()
	})
	return list, err
}

// ListAllExternalWatches returns watch rules across all spaces on this manager, optionally filtered by status.
func (s *Store) ListAllExternalWatches(ctx context.Context, status assistantwire.ExternalWatchStatus) ([]assistantwire.ExternalWatch, error) {
	list := []assistantwire.ExternalWatch{}
	err := db.ReadSnapshot(ctx, s.database, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+watchSelectColumns+`
			FROM assistant_external_watches
			WHERE ($1 = '' OR status = $1)
			ORDER BY (status = 'active') DESC, updated_at DESC, id`, status)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			row, err := scanWatch(rows)
			if err != nil {
				return err
			}
			list = append(list, row)
		}
		return rows.Err()
	})
	return list, err
}

// SetExternalWatchStatus updates a watch rule's lifecycle status and keeps its paired binding mode in sync.
func (s *Store) SetExternalWatchStatus(ctx context.Context, id assistantwire.ExternalWatchID, status assistantwire.ExternalWatchStatus, now time.Time) (assistantwire.ExternalWatch, error) {
	var out assistantwire.ExternalWatch
	now = now.UTC()
	mode := "off"
	if status == assistantwire.ExternalWatchActive {
		mode = "realtime"
	}
	err := s.database.Transaction(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = scanWatch(tx.QueryRow(ctx, `
			UPDATE assistant_external_watches
			SET status = $2, updated_at = $3
			WHERE id = $1
			RETURNING `+watchSelectColumns, id, status, now))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrWatchNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE assistant_external_bindings
			SET policy = jsonb_set(policy, '{mode}', to_jsonb($2::text))
			WHERE target_kind = 'watch' AND target_id = $1`, id, mode)
		return err
	})
	return out, err
}

// DeleteExternalWatch removes a watch rule, cascading to its paired binding and hit receipts.
func (s *Store) DeleteExternalWatch(ctx context.Context, id assistantwire.ExternalWatchID) error {
	var deleted assistantwire.ExternalWatchID
	err := s.database.QueryRow(ctx, `DELETE FROM assistant_external_watches WHERE id = $1 RETURNING id`, id).Scan(&deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrWatchNotFound
	}
	return err
}

// ClaimExternalWatchHit durably claims a single trigger of (watch_id, event_key) while the watch is active.
// If the watch is one-shot, it atomically marks the watch completed and disables its paired binding in the same transaction.
func (s *Store) ClaimExternalWatchHit(ctx context.Context, id assistantwire.ExternalWatchID, eventKey string, now time.Time) (assistantwire.ExternalWatch, bool, error) {
	var out assistantwire.ExternalWatch
	var claimed bool
	now = now.UTC()
	err := s.database.Transaction(ctx, func(tx pgx.Tx) error {
		cur, err := scanWatch(tx.QueryRow(ctx, `SELECT `+watchSelectColumns+` FROM assistant_external_watches WHERE id = $1 FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && cur.Status != assistantwire.ExternalWatchActive) {
			return nil
		}
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO assistant_external_watch_hits (watch_id, event_key, triggered_at)
			VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING`, id, eventKey, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			out = cur
			return nil
		}
		nextStatus := cur.Status
		if cur.OneShot {
			nextStatus = assistantwire.ExternalWatchCompleted
		}
		out, err = scanWatch(tx.QueryRow(ctx, `
			UPDATE assistant_external_watches
			SET trigger_count = trigger_count + 1, last_triggered_at = $2, updated_at = $2, status = $3
			WHERE id = $1
			RETURNING `+watchSelectColumns, id, now, nextStatus))
		if err != nil {
			return err
		}
		if cur.OneShot {
			if _, err := tx.Exec(ctx, `
				UPDATE assistant_external_bindings
				SET policy = jsonb_set(policy, '{mode}', '"off"'::jsonb)
				WHERE target_kind = 'watch' AND target_id = $1`, id); err != nil {
				return err
			}
		}
		claimed = true
		return nil
	})
	return out, claimed, err
}

// ReleaseExternalWatchHit rolls back a previously claimed trigger of (watch_id, event_key)
// when downstream delivery fails with a definite error, allowing a subsequent worker retry
// to re-claim the hit. For one-shot watches that completed on claim, it restores active status
// and re-enables the paired binding without overriding a manual pause.
func (s *Store) ReleaseExternalWatchHit(ctx context.Context, id assistantwire.ExternalWatchID, eventKey string, now time.Time) error {
	now = now.UTC()
	return s.database.Transaction(ctx, func(tx pgx.Tx) error {
		cur, err := scanWatch(tx.QueryRow(ctx, `SELECT `+watchSelectColumns+` FROM assistant_external_watches WHERE id = $1 FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			DELETE FROM assistant_external_watch_hits
			WHERE watch_id = $1 AND event_key = $2`, id, eventKey)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		nextStatus := cur.Status
		reopen := cur.OneShot && cur.Status == assistantwire.ExternalWatchCompleted
		if reopen {
			nextStatus = assistantwire.ExternalWatchActive
		}
		if _, err := tx.Exec(ctx, `
			UPDATE assistant_external_watches
			SET trigger_count = GREATEST(trigger_count - 1, 0), updated_at = $2, status = $3
			WHERE id = $1`, id, now, nextStatus); err != nil {
			return err
		}
		if reopen {
			_, err = tx.Exec(ctx, `
				UPDATE assistant_external_bindings
				SET policy = jsonb_set(policy, '{mode}', '"realtime"'::jsonb)
				WHERE target_kind = 'watch' AND target_id = $1`, id)
			return err
		}
		return nil
	})
}

const (
	watchAckWindow     = time.Hour
	watchAckPerHour    = 10
	watchAckPruneBatch = 100
)

func (s *Store) ClaimExternalWatchAck(ctx context.Context, id assistantwire.ExternalWatchID, threadKey string, now time.Time) (bool, error) {
	var claimed bool
	now = now.UTC()
	since := now.Add(-watchAckWindow)
	err := s.database.Transaction(ctx, func(tx pgx.Tx) error {
		var locked assistantwire.ExternalWatchID
		err := tx.QueryRow(ctx, `SELECT id FROM assistant_external_watches WHERE id = $1 FOR UPDATE`, id).Scan(&locked)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var recent int
		if err := tx.QueryRow(ctx, `
			SELECT count(*)
			FROM assistant_external_watch_acks
			WHERE watch_id = $1 AND acked_at > $2`, id, since).Scan(&recent); err != nil {
			return err
		}
		if recent < watchAckPerHour {
			tag, err := tx.Exec(ctx, `
				INSERT INTO assistant_external_watch_acks (thread_key, watch_id, acked_at)
				VALUES ($1, $2, $3)
				ON CONFLICT (thread_key) DO UPDATE SET watch_id = EXCLUDED.watch_id, acked_at = EXCLUDED.acked_at
				WHERE assistant_external_watch_acks.acked_at <= $4`, threadKey, id, now, since)
			if err != nil {
				return err
			}
			claimed = tag.RowsAffected() == 1
		}
		_, err = tx.Exec(ctx, `
			DELETE FROM assistant_external_watch_acks
			WHERE thread_key IN (
				SELECT thread_key FROM assistant_external_watch_acks
				WHERE acked_at <= $1
				LIMIT $2
				FOR UPDATE SKIP LOCKED)`, since, watchAckPruneBatch)
		return err
	})
	return claimed && err == nil, err
}

// activeWatchesForPath loads all active watch rules bound to any reference in path.
func activeWatchesForPath(ctx context.Context, tx pgx.Tx, path []assistantwire.ExternalRef) ([]assistantwire.ExternalWatch, error) {
	rows, err := tx.Query(ctx, `
		SELECT `+watchSelectColumns+`
		FROM assistant_external_watches
		WHERE status = 'active'
		  AND external_ref IN (SELECT value FROM jsonb_array_elements($1::jsonb))
		ORDER BY created_at, id`, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var watches []assistantwire.ExternalWatch
	for rows.Next() {
		w, err := scanWatch(rows)
		if err != nil {
			return nil, err
		}
		watches = append(watches, w)
	}
	return watches, rows.Err()
}
