package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const SpaceAnchorsMost = 8

var (
	ErrSpaceAnchorNotFound = errors.New("space anchor not found")
	ErrSpaceAnchorLimit    = errors.New("space anchor limit reached")
	ErrSpaceAnchorRevision = errors.New("space anchor revision changed")
	// ErrSpaceAnchorConflict is the name callers map to HTTP 409.
	ErrSpaceAnchorConflict = ErrSpaceAnchorRevision
	ErrSpaceAnchorTooMany  = ErrSpaceAnchorLimit
)

// SpaceAnchor is one stored discussion anchor. Payload holds projects, relations, boundaries and open as JSON.
type SpaceAnchor struct {
	SpaceSlug string          `json:"space_slug"`
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Active    bool            `json:"active"`
	Goal      string          `json:"goal"`
	Payload   json.RawMessage `json:"payload"`
	Revision  int64           `json:"revision"`
	UpdatedAt time.Time       `json:"updated_at"`
	UpdatedBy string          `json:"updated_by"`
}

const spaceAnchorColumns = `space_slug, id, title, active, goal, payload, revision, updated_at, updated_by`

func scanSpaceAnchor(row pgx.Row) (SpaceAnchor, error) {
	var a SpaceAnchor
	var payload []byte
	err := row.Scan(&a.SpaceSlug, &a.ID, &a.Title, &a.Active, &a.Goal, &payload, &a.Revision, &a.UpdatedAt, &a.UpdatedBy)
	a.Payload = json.RawMessage(payload)
	return a, err
}

// SpaceAnchors lists every card of one space, newest first.
func (d *DB) SpaceAnchors(ctx context.Context, spaceSlug string) ([]SpaceAnchor, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+spaceAnchorColumns+` FROM assistant_space_anchors
		WHERE space_slug = $1 ORDER BY updated_at DESC, id ASC`, spaceSlug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SpaceAnchor
	for rows.Next() {
		a, err := scanSpaceAnchor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ActiveSpaceAnchor returns the space's one active card, or ok=false when none is active.
func (d *DB) ActiveSpaceAnchor(ctx context.Context, spaceSlug string) (a SpaceAnchor, ok bool, err error) {
	a, err = scanSpaceAnchor(d.pool.QueryRow(ctx, `SELECT `+spaceAnchorColumns+` FROM assistant_space_anchors
		WHERE space_slug = $1 AND active`, spaceSlug))
	if errors.Is(err, pgx.ErrNoRows) {
		return SpaceAnchor{}, false, nil
	}
	if err != nil {
		return SpaceAnchor{}, false, err
	}
	return a, true, nil
}

// SpaceAnchor reads one card.
func (d *DB) SpaceAnchor(ctx context.Context, spaceSlug, id string) (SpaceAnchor, error) {
	a, err := scanSpaceAnchor(d.pool.QueryRow(ctx, `SELECT `+spaceAnchorColumns+` FROM assistant_space_anchors
		WHERE space_slug = $1 AND id = $2`, spaceSlug, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return SpaceAnchor{}, ErrSpaceAnchorNotFound
	}
	return a, err
}

// SaveSpaceAnchor creates (baseRevision 0) or updates a card with compare-and-swap. Activating a card atomically
// deactivates the previous one and advances its revision. A per-space advisory lock also makes the eight-card limit
// hold across concurrent writers and manager processes.
func (d *DB) SaveSpaceAnchor(ctx context.Context, a SpaceAnchor, baseRevision int64) (SpaceAnchor, error) {
	if len(a.Payload) == 0 {
		a.Payload = json.RawMessage(`{}`)
	}
	err := d.Transaction(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
			"assistant_space_anchors:"+a.SpaceSlug); err != nil {
			return err
		}
		if baseRevision == 0 {
			// An existing id is a creation conflict even when the space already has eight cards: conflict semantics
			// must not depend on which limit the request hits first.
			var existing int
			err := tx.QueryRow(ctx, `SELECT 1 FROM assistant_space_anchors WHERE space_slug = $1 AND id = $2`,
				a.SpaceSlug, a.ID).Scan(&existing)
			if err == nil {
				return ErrSpaceAnchorConflict
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			var count int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM assistant_space_anchors WHERE space_slug = $1`,
				a.SpaceSlug).Scan(&count); err != nil {
				return err
			}
			if count >= SpaceAnchorsMost {
				return ErrSpaceAnchorLimit
			}
			if err := clearActiveSpaceAnchor(ctx, tx, a.SpaceSlug, a.ID, a.UpdatedBy, a.Active); err != nil {
				return err
			}
			err = tx.QueryRow(ctx, `INSERT INTO assistant_space_anchors
				(space_slug, id, title, active, goal, payload, revision, updated_by)
				VALUES ($1, $2, $3, $4, $5, $6, 1, $7)
				RETURNING revision, updated_at`,
				a.SpaceSlug, a.ID, a.Title, a.Active, a.Goal, []byte(a.Payload), a.UpdatedBy).
				Scan(&a.Revision, &a.UpdatedAt)
			if isUniqueViolation(err) {
				return ErrSpaceAnchorConflict
			}
			return err
		}
		var current int64
		err := tx.QueryRow(ctx, `SELECT revision FROM assistant_space_anchors
			WHERE space_slug = $1 AND id = $2 FOR UPDATE`, a.SpaceSlug, a.ID).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSpaceAnchorNotFound
		}
		if err != nil {
			return err
		}
		if current != baseRevision {
			return ErrSpaceAnchorRevision
		}
		if err := clearActiveSpaceAnchor(ctx, tx, a.SpaceSlug, a.ID, a.UpdatedBy, a.Active); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `UPDATE assistant_space_anchors
			SET title = $3, active = $4, goal = $5, payload = $6,
				revision = revision + 1, updated_at = now(), updated_by = $7
			WHERE space_slug = $1 AND id = $2 AND revision = $8
			RETURNING revision, updated_at`,
			a.SpaceSlug, a.ID, a.Title, a.Active, a.Goal, []byte(a.Payload), a.UpdatedBy, baseRevision).
			Scan(&a.Revision, &a.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSpaceAnchorRevision
		}
		return err
	})
	return a, err
}

func clearActiveSpaceAnchor(ctx context.Context, tx pgx.Tx, spaceSlug, exceptID, updatedBy string, activating bool) error {
	if !activating {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE assistant_space_anchors
		SET active = FALSE, revision = revision + 1, updated_at = now(), updated_by = $3
		WHERE space_slug = $1 AND id <> $2 AND active`, spaceSlug, exceptID, updatedBy)
	return err
}

// DeleteSpaceAnchor removes a card. baseRevision > 0 makes deletion conditional on that revision; 0 deletes
// unconditionally. Deleting the active card leaves the space without an active anchor.
func (d *DB) DeleteSpaceAnchor(ctx context.Context, spaceSlug, id string, baseRevision int64) error {
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
			"assistant_space_anchors:"+spaceSlug); err != nil {
			return err
		}
		if baseRevision > 0 {
			var current int64
			err := tx.QueryRow(ctx, `SELECT revision FROM assistant_space_anchors
				WHERE space_slug = $1 AND id = $2 FOR UPDATE`, spaceSlug, id).Scan(&current)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrSpaceAnchorNotFound
			}
			if err != nil {
				return err
			}
			if current != baseRevision {
				return ErrSpaceAnchorRevision
			}
		}
		tag, err := tx.Exec(ctx, `DELETE FROM assistant_space_anchors WHERE space_slug = $1 AND id = $2`, spaceSlug, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrSpaceAnchorNotFound
		}
		return nil
	})
}

func isUniqueViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}
