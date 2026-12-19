package externalsourcestore

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// ConfiguredExternalRefs finds explicit owner routing configuration (direction/todo bindings or scoped policies).
// A repository projection participates in lookup after opt-in, and watch rules use ExternalInboxCaptureRefs.
func (s *Store) ConfiguredExternalRefs(ctx context.Context, refs []assistantwire.ExternalRef) ([]assistantwire.ExternalRef, error) {
	scoped, _, err := s.ExternalInboxCaptureRefs(ctx, refs)
	return scoped, err
}

// ExternalInboxCaptureRefs returns, in one snapshot, which refs in refs have scoped direction/todo routing
// configured (scoped) and which refs have at least one active watch rule (watched).
func (s *Store) ExternalInboxCaptureRefs(ctx context.Context, refs []assistantwire.ExternalRef) (scoped, watched []assistantwire.ExternalRef, err error) {
	err = db.ReadSnapshot(ctx, s.database, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT ref,
			       (EXISTS (SELECT 1 FROM assistant_external_bindings WHERE external_ref = ref AND target_kind <> 'watch' AND policy ? 'mode')
			        OR EXISTS (SELECT 1 FROM assistant_external_source_policies WHERE external_ref = ref AND policy ? 'mode')) AS has_scoped,
			       EXISTS (SELECT 1 FROM assistant_external_watches WHERE external_ref = ref AND status = 'active') AS has_watch
			FROM jsonb_array_elements($1::jsonb) AS path(ref)`, refs)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var ref assistantwire.ExternalRef
			var hasScoped, hasWatch bool
			if err := rows.Scan(&ref, &hasScoped, &hasWatch); err != nil {
				return err
			}
			if hasScoped {
				scoped = append(scoped, ref)
			}
			if hasWatch {
				watched = append(watched, ref)
			}
		}
		return rows.Err()
	})
	return scoped, watched, err
}

func (s *Store) ExternalRoutingConfiguration(ctx context.Context, path []assistantwire.ExternalRef) (assistantwire.ExternalRoutingConfiguration, error) {
	out := assistantwire.ExternalRoutingConfiguration{Lookup: assistantwire.ExternalBindingLookup{Path: path}}
	if len(path) == 0 {
		return out, errors.New("external routing path is empty")
	}
	err := db.ReadSnapshot(ctx, s.database, func(tx pgx.Tx) error {
		var err error
		out.Lookup.Matches, err = lookupMatches(ctx, tx, path)
		if err != nil {
			return err
		}
		out.Policies, err = scopedPolicies(ctx, tx, path)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT id, external_ref, target_kind, target_id, policy FROM assistant_external_bindings
			WHERE external_ref IN (SELECT value FROM jsonb_array_elements($1::jsonb))`, path)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			row, err := scanBinding(rows)
			if err != nil {
				return err
			}
			out.Bindings = append(out.Bindings, row)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		out.Watches, err = activeWatchesForPath(ctx, tx, path)
		return err
	})
	return out, err
}

// SaveExternalInboxItems durably accepts source events and the corresponding Inbox
// changes together. Receipt identity is independent of Inbox row and binding ids.
func (s *Store) SaveExternalInboxItems(ctx context.Context, rows []db.InboxRow, events []assistantwire.ExternalInboxEvent, now time.Time) error {
	return s.database.Transaction(ctx, func(tx pgx.Tx) error {
		if err := db.WriteInboxItems(ctx, tx, rows); err != nil {
			return err
		}
		return WriteExternalInboxEvents(ctx, tx, events, now)
	})
}

// WriteExternalInboxEvents admits receipts in the caller's transaction.
func WriteExternalInboxEvents(ctx context.Context, tx pgx.Tx, events []assistantwire.ExternalInboxEvent, now time.Time) error {
	var batch pgx.Batch
	for _, event := range events {
		// The ID derives from (ref, event_id), so either conflict is a duplicate.
		batch.Queue(`
			INSERT INTO assistant_external_inbox_events (id, external_ref, event_id, input, received_at, ready_at, watch_only)
			VALUES ($1, $2, $3, $4, $5, $5, $6)
			ON CONFLICT DO NOTHING`, event.Key, event.Ref, event.EventID, event, now, event.WatchOnly)
	}
	return tx.SendBatch(ctx, &batch).Close()
}

var errReceiptTaken = errors.New("another route owns the Inbox event")

// ClaimLegacyExternalInbox uses the same receipt key as scoped routing. A legacy
// receipt is complete from the scoped worker's point of view. Only the original
// Inbox version and recipient can retry it, through the legacy delivery path.
func (s *Store) ClaimLegacyExternalInbox(ctx context.Context, events []assistantwire.ExternalInboxEvent, owner string, now time.Time) (bool, error) {
	ordered := slices.Clone(events)
	slices.SortFunc(ordered, func(a, b assistantwire.ExternalInboxEvent) int { return cmp.Compare(a.Key, b.Key) })
	err := s.database.Transaction(ctx, func(tx pgx.Tx) error {
		for _, event := range ordered {
			tag, err := tx.Exec(ctx, `
				INSERT INTO assistant_external_inbox_events (id, external_ref, event_id, input, received_at, ready_at, completed)
				VALUES ($1, $2, $3, jsonb_build_object('legacy_forward_claim', $4::text), $5, $5, TRUE)
				ON CONFLICT DO NOTHING`, event.Key, event.Ref, event.EventID, owner, now)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 0 {
				continue
			}
			var watchOnly bool
			var existingClaim string
			err = tx.QueryRow(ctx, `
				SELECT watch_only, COALESCE(input->>'legacy_forward_claim', '')
				FROM assistant_external_inbox_events WHERE external_ref = $1 AND event_id = $2
				FOR UPDATE`,
				event.Ref, event.EventID).Scan(&watchOnly, &existingClaim)
			if err != nil {
				return err
			}
			if existingClaim == owner {
				continue
			}
			if watchOnly && existingClaim == "" {
				if _, err := tx.Exec(ctx, `
					UPDATE assistant_external_inbox_events
					SET input = input || jsonb_build_object('legacy_forward_claim', $3::text)
					WHERE external_ref = $1 AND event_id = $2`,
					event.Ref, event.EventID, owner); err != nil {
					return err
				}
				continue
			}
			return errReceiptTaken
		}
		return nil
	})
	if errors.Is(err, errReceiptTaken) {
		return false, nil
	}
	return err == nil, err
}

const externalInboxSweepLeaseName = "persona.external_inbox_sweep"

// AcquireExternalInboxSweepLease claims the named background lease that serializes external inbox
// planning and delivery across overlapping manager processes without holding a DB transaction (#18578).
func (s *Store) AcquireExternalInboxSweepLease(ctx context.Context, holder string, ttl time.Duration) (*db.ManagerBackgroundLease, error) {
	return s.database.AcquireManagerBackgroundLease(ctx, externalInboxSweepLeaseName, holder, ttl)
}

// RenewExternalInboxSweepLease extends the active external inbox sweep lease between checkpoints.
func (s *Store) RenewExternalInboxSweepLease(ctx context.Context, lease *db.ManagerBackgroundLease, ttl time.Duration) error {
	return s.database.RenewManagerBackgroundLease(ctx, lease, ttl)
}

// ReleaseExternalInboxSweepLease releases the external inbox sweep lease held by this sweep.
func (s *Store) ReleaseExternalInboxSweepLease(ctx context.Context, lease *db.ManagerBackgroundLease) error {
	return s.database.ReleaseManagerBackgroundLease(ctx, lease)
}

func (s *Store) ReadyExternalInboxEvents(ctx context.Context, now time.Time, limit int) ([]assistantwire.ExternalInboxWork, error) {
	var work []assistantwire.ExternalInboxWork
	err := db.ReadSnapshot(ctx, s.database, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT input, received_at, plan, watch_only FROM assistant_external_inbox_events
			WHERE NOT completed AND ready_at <= $1 ORDER BY ready_at, id LIMIT $2`, now, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var row assistantwire.ExternalInboxWork
			var watchOnly bool
			if err := rows.Scan(&row.ExternalInboxEvent, &row.ReceivedAt, &row.Plan, &watchOnly); err != nil {
				return err
			}
			row.WatchOnly = row.WatchOnly || watchOnly
			work = append(work, row)
		}
		return rows.Err()
	})
	return work, err
}

// RecentExternalInboxOwners includes reserved decisions as well as completed ones.
// Completed receipts keep only the owner, and discard the source content.
func (s *Store) RecentExternalInboxOwners(ctx context.Context, ref assistantwire.ExternalRef, except string) ([]assistantwire.ExternalInboxDelivery, error) {
	var owners []assistantwire.ExternalInboxDelivery
	err := db.ReadSnapshot(ctx, s.database, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT plan->'owner' FROM assistant_external_inbox_events
			WHERE external_ref = $1 AND plan ? 'owner' AND id <> $2 AND event_id NOT LIKE 'manual:%'
			ORDER BY received_at DESC LIMIT 32`, ref, except)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var owner assistantwire.ExternalInboxDelivery
			if err := rows.Scan(&owner); err != nil {
				return err
			}
			owners = append(owners, owner)
		}
		return rows.Err()
	})
	return owners, err
}

// SaveExternalInboxProgress persists decisions, retries, and terminal receipts.
func (s *Store) SaveExternalInboxProgress(ctx context.Context, key string, when time.Time, plan *assistantwire.ExternalInboxPlan, complete bool) error {
	return s.database.Transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE assistant_external_inbox_events
			SET ready_at = $2, completed = $4,
			    plan = CASE WHEN $4 THEN jsonb_strip_nulls(jsonb_build_object('owner', $3::jsonb->'owner')) ELSE $3::jsonb END,
			    input = CASE
			        WHEN NOT $4 THEN input
			        WHEN input ? 'legacy_forward_claim' THEN jsonb_build_object('legacy_forward_claim', input->'legacy_forward_claim')
			        ELSE '{}'::jsonb
			    END
			WHERE id = $1 AND NOT completed`, key, when, plan, complete)
		return err
	})
}

// LoadExternalInboxItem reads the Inbox row of a receipt discovered by a manager
// whose Inbox was already loaded when another manager committed the round.
func (s *Store) LoadExternalInboxItem(ctx context.Context, id assistantwire.ExternalInboxItemID) (json.RawMessage, error) {
	var raw json.RawMessage
	err := s.database.QueryRow(ctx, `SELECT data FROM inbox_items WHERE id = $1`, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return raw, err
}
