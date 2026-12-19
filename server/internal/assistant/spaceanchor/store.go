package spaceanchor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// Repository is the narrow PostgreSQL persistence surface. *db.DB implements it; the assistant asserts this
// interface on its store so test stores and managers without a database keep working unchanged.
type Repository interface {
	SpaceAnchors(context.Context, string) ([]db.SpaceAnchor, error)
	ActiveSpaceAnchor(context.Context, string) (db.SpaceAnchor, bool, error)
	SpaceAnchor(context.Context, string, string) (db.SpaceAnchor, error)
	SaveSpaceAnchor(context.Context, db.SpaceAnchor, int64) (db.SpaceAnchor, error)
	DeleteSpaceAnchor(context.Context, string, string, int64) error
}

var _ Repository = (*db.DB)(nil)

// ErrDirty marks a stored row that fails read-side decoding or validation. Its untrusted contents must not be
// rendered; the context injects one actionable diagnostic line instead.
var ErrDirty = errors.New("stored discussion anchor is invalid")

// CardFromRow decodes a row without validating it. Management GET uses this so a damaged row remains visible enough
// to delete or repair.
func CardFromRow(row db.SpaceAnchor) (Card, error) {
	var p Payload
	trimmed := bytes.TrimSpace(row.Payload)
	if len(trimmed) == 0 || trimmed[0] != '{' || json.Unmarshal(trimmed, &p) != nil {
		return Card{}, fmt.Errorf("%w: payload is not a JSON object", ErrDirty)
	}
	return Card{
		SpaceSlug: row.SpaceSlug, ID: row.ID, Title: row.Title, Active: row.Active, Goal: row.Goal,
		Payload: p, Revision: row.Revision, UpdatedAt: row.UpdatedAt.UTC().Format(time.RFC3339),
		UpdatedBy: row.UpdatedBy,
	}, nil
}

func rowFromCard(c Card, spaceSlug string) (db.SpaceAnchor, error) {
	if c.Projects == nil {
		c.Projects = []string{}
	}
	if c.Relations == nil {
		c.Relations = []Relation{}
	}
	if c.Boundaries == nil {
		c.Boundaries = []Boundary{}
	}
	if c.Open == nil {
		c.Open = []OpenQuestion{}
	}
	payload, err := json.Marshal(c.Payload)
	if err != nil {
		return db.SpaceAnchor{}, err
	}
	return db.SpaceAnchor{SpaceSlug: spaceSlug, ID: c.ID, Title: c.Title, Active: c.Active, Goal: c.Goal,
		Payload: payload, UpdatedBy: c.UpdatedBy}, nil
}

// Save validates and writes a card. baseRevision 0 creates; any other value must equal the row's current revision.
func Save(ctx context.Context, repo Repository, spaceSlug string, c Card, baseRevision int64, boundProjects []string) (Card, error) {
	if !ValidSpaceSlug(spaceSlug) {
		return Card{}, invalid("space_slug", "is invalid")
	}
	if err := Validate(c, boundProjects); err != nil {
		return Card{}, err
	}
	row, err := rowFromCard(c, spaceSlug)
	if err != nil {
		return Card{}, err
	}
	saved, err := repo.SaveSpaceAnchor(ctx, row, baseRevision)
	if err != nil {
		return Card{}, mapStoreError(err)
	}
	out, err := CardFromRow(saved)
	if err != nil {
		return Card{}, err
	}
	return out, nil
}

// Delete removes a card, optionally requiring baseRevision when it is positive.
func Delete(ctx context.Context, repo Repository, spaceSlug, id string, baseRevision int64) error {
	if !ValidSpaceSlug(spaceSlug) {
		return invalid("space_slug", "is invalid")
	}
	if !ValidID(id) {
		return invalid("id", "must match the anchor id pattern")
	}
	return mapStoreError(repo.DeleteSpaceAnchor(ctx, spaceSlug, id, baseRevision))
}

// MaxStoredPayloadBytes is the raw JSONB read guard. PostgreSQL expands JSONB whitespace when it returns a row, so
// this is deliberately wider than the canonical 2048-byte write limit; Validate applies that canonical limit after
// decoding.
const MaxStoredPayloadBytes = 4096

// Active returns the active row decoded and validated against the space's current bindings. ok=false means there is
// no active card. A damaged row returns ErrDirty; callers must not fall back to derivation as if it were absent.
func Active(ctx context.Context, repo Repository, spaceSlug string, boundProjects []string) (Card, bool, error) {
	row, ok, err := repo.ActiveSpaceAnchor(ctx, spaceSlug)
	if err != nil || !ok {
		return Card{}, ok, err
	}
	c, err := CardFromRow(row)
	if err != nil {
		return Card{}, true, err
	}
	if len(row.Payload) > MaxStoredPayloadBytes {
		return Card{}, true, fmt.Errorf("%w: payload is larger than %d raw bytes", ErrDirty, MaxStoredPayloadBytes)
	}
	if err := Validate(c, boundProjects); err != nil {
		return Card{}, true, fmt.Errorf("%w: %w", ErrDirty, err)
	}
	return c, true, nil
}

// List returns all rows. Invalid rows are returned as ErrDirty entries only through invalidIDs; valid cards are
// still returned so a management client can repair the rest.
func List(ctx context.Context, repo Repository, spaceSlug string) (cards []Card, invalidIDs []string, err error) {
	rows, err := repo.SpaceAnchors(ctx, spaceSlug)
	if err != nil {
		return nil, nil, mapStoreError(err)
	}
	cards = make([]Card, 0, len(rows))
	for _, row := range rows {
		c, err := CardFromRow(row)
		if err != nil {
			invalidIDs = append(invalidIDs, row.ID)
			continue
		}
		cards = append(cards, c)
	}
	return cards, invalidIDs, nil
}

func mapStoreError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, db.ErrSpaceAnchorNotFound):
		return ErrNotFound
	case errors.Is(err, db.ErrSpaceAnchorRevision):
		return ErrConflict
	case errors.Is(err, db.ErrSpaceAnchorLimit):
		return ErrLimit
	default:
		return err
	}
}
