// Package tonecardstore keeps the assistant's tone cards and their bindings in Postgres (docs/assistant/tone-cards.md):
// every revision of the whole set, append-only, each save a compare-and-set on the revision it started from.
//
//persona:layer application
package tonecardstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

var (
	// ErrStale is a save whose base is no longer the current revision: someone saved first.
	ErrStale = errors.New("the tone cards changed since this change was prepared")
	// ErrNotFound is a revision that was never saved.
	ErrNotFound = errors.New("no such tone card revision")
	// errNoDatabase is a Store made without a pool (a nil *Store too).
	errNoDatabase = errors.New("tone cards have no database")
)

// Store uses the manager's pool. What it saves has been checked by the tone card adapter (tonecardadapt.Check).
type Store struct{ database *db.DB }

func New(database *db.DB) *Store { return &Store{database: database} }

// Current is the latest revision, or the empty set at revision 0 before the first save.
func (s *Store) Current(ctx context.Context) (assistantwire.ToneSet, error) {
	if s == nil || s.database == nil {
		return assistantwire.ToneSet{}, errNoDatabase
	}
	set, err := s.read(ctx, `SELECT revision, at, cards, bindings FROM assistant_tone_sets ORDER BY revision DESC LIMIT 1`)
	if errors.Is(err, ErrNotFound) {
		return empty(), nil
	}
	return set, err
}

// At is revision rev as it was saved; revision 0 is the empty set.
func (s *Store) At(ctx context.Context, rev assistantwire.ToneRevision) (assistantwire.ToneSet, error) {
	if rev == 0 {
		return empty(), nil
	}
	if s == nil || s.database == nil {
		return assistantwire.ToneSet{}, errNoDatabase
	}
	return s.read(ctx, `SELECT revision, at, cards, bindings FROM assistant_tone_sets WHERE revision = $1`, int64(rev))
}

// Save appends next as revision base + 1 when base is still the current revision, else ErrStale. Its At, when zero,
// is now. byExtension names the extension that proposed it ("" for the owner's own device), reason says why and
// approval is the owner's confirmation card it comes from ("" for none); a card that already saved a revision is
// ErrStale too.
func (s *Store) Save(ctx context.Context, base assistantwire.ToneRevision, next assistantwire.ToneSet, byExtension, reason string, approval assistantwire.ToneApprovalID) (assistantwire.ToneSet, error) {
	if s == nil || s.database == nil {
		return assistantwire.ToneSet{}, errNoDatabase
	}
	if base < 0 || base >= assistantwire.ToneRevisionMost {
		return assistantwire.ToneSet{}, fmt.Errorf("tone card base revision %d is out of range", base)
	}
	next.Revision = base + 1
	if next.At.IsZero() {
		next.At = time.Now()
	}
	next.At = next.At.UTC().Truncate(time.Microsecond)
	if next.Cards == nil {
		next.Cards = []assistantwire.ToneCard{}
	}
	if next.Bindings == nil {
		next.Bindings = []assistantwire.ToneBinding{}
	}
	cards, err := json.Marshal(next.Cards)
	if err != nil {
		return assistantwire.ToneSet{}, err
	}
	bindings, err := json.Marshal(next.Bindings)
	if err != nil {
		return assistantwire.ToneSet{}, err
	}
	// The head is read in the insert itself; two saves on one base that both read it meet at the primary key.
	err = s.database.QueryRow(ctx, `
		INSERT INTO assistant_tone_sets (revision, at, base, cards, bindings, by_extension, reason, approval)
		SELECT $1::bigint + 1, $2, $1::bigint, $3::jsonb, $4::jsonb, $5, $6, $7
		WHERE (SELECT coalesce(max(revision), 0) FROM assistant_tone_sets) = $1::bigint
		RETURNING revision`, int64(base), next.At, cards, bindings, byExtension, reason, string(approval)).Scan(&next.Revision)
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows), errors.As(err, &pg) && pg.Code == "23505":
		return assistantwire.ToneSet{}, ErrStale
	case err != nil:
		return assistantwire.ToneSet{}, err
	}
	return next, nil
}

// SavedBy is the revision the owner's confirmation card approval saved, 0 when it saved none.
func (s *Store) SavedBy(ctx context.Context, approval assistantwire.ToneApprovalID) (assistantwire.ToneRevision, error) {
	if s == nil || s.database == nil {
		return 0, errNoDatabase
	}
	if approval == "" {
		return 0, nil
	}
	var rev int64
	err := s.database.QueryRow(ctx, `SELECT revision FROM assistant_tone_sets WHERE approval = $1`, string(approval)).Scan(&rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return assistantwire.ToneRevision(rev), err
}

// CardVersion is the highest version card id had in any revision, 0 when no revision ever held it. Versions only grow,
// so it is the card's last version, also for a card retired since.
func (s *Store) CardVersion(ctx context.Context, id assistantwire.ToneCardID) (assistantwire.ToneCardVersion, error) {
	if s == nil || s.database == nil {
		return 0, errNoDatabase
	}
	var v int64
	err := s.database.QueryRow(ctx, `
		SELECT coalesce(max((c->>'version')::bigint), 0)
		FROM assistant_tone_sets, jsonb_array_elements(cards) AS c
		WHERE c->>'id' = $1`, string(id)).Scan(&v)
	return assistantwire.ToneCardVersion(v), err
}

func (s *Store) read(ctx context.Context, query string, args ...any) (assistantwire.ToneSet, error) {
	var (
		set             assistantwire.ToneSet
		cards, bindings []byte
	)
	err := s.database.QueryRow(ctx, query, args...).Scan(&set.Revision, &set.At, &cards, &bindings)
	if errors.Is(err, pgx.ErrNoRows) {
		return assistantwire.ToneSet{}, ErrNotFound
	}
	if err != nil {
		return assistantwire.ToneSet{}, err
	}
	if err := json.Unmarshal(cards, &set.Cards); err != nil {
		return assistantwire.ToneSet{}, fmt.Errorf("tone card revision %d: cards: %w", set.Revision, err)
	}
	if err := json.Unmarshal(bindings, &set.Bindings); err != nil {
		return assistantwire.ToneSet{}, fmt.Errorf("tone card revision %d: bindings: %w", set.Revision, err)
	}
	if set.Cards == nil {
		set.Cards = []assistantwire.ToneCard{}
	}
	if set.Bindings == nil {
		set.Bindings = []assistantwire.ToneBinding{}
	}
	return set, nil
}

// empty is the set before the first save: no cards, no bindings, revision 0.
func empty() assistantwire.ToneSet {
	return assistantwire.ToneSet{Cards: []assistantwire.ToneCard{}, Bindings: []assistantwire.ToneBinding{}}
}
