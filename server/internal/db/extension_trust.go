package db

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// What an extension may read of the assistant's sensitive information (#13246, migrations/manager/
// 20261122225047_assistant_extension_trust.sql). The manager checks the values; the store keeps what it is given.

// ExtensionTrust is one extension's: whether it is the user's own, and the sensitive categories it was granted.
type ExtensionTrust struct {
	Extension  string
	Trust      string // "owner" or "third_party"; "" when no row says
	Categories []string
	Revision   string
}

// DefaultExtensionTrustRevision is the baseline for an extension with no stored trust or grants.
const DefaultExtensionTrustRevision = "unset"

// ErrExtensionTrustMoved means a replacement needs a current revision.
var ErrExtensionTrustMoved = errors.New("extension trust changed")

// ExtensionTrustOf reads one extension's trust level. An absent row has an empty level.
func (d *DB) ExtensionTrustOf(ctx context.Context, extension string) (string, error) {
	var trust string
	err := d.pool.QueryRow(ctx, `SELECT trust FROM assistant_extension_trust WHERE extension_id = $1`, extension).Scan(&trust)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return trust, err
}

// ExtensionTrusts are every extension a trust or a grant was kept for, by extension id.
func (d *DB) ExtensionTrusts(ctx context.Context) (map[string]ExtensionTrust, error) {
	return extensionTrusts(ctx, d.pool, "")
}

// Read trust and grants from one statement snapshot, including older grant rows without a trust row.
func extensionTrusts(ctx context.Context, q rowQuerier, extension string) (map[string]ExtensionTrust, error) {
	rows, err := q.Query(ctx, `
		SELECT extension_id, COALESCE(t.trust, ''), COALESCE(t.updated_at, 'epoch'::timestamptz), g.categories
		FROM assistant_extension_trust t
		FULL JOIN (
			SELECT extension_id, array_agg(category ORDER BY category) AS categories
			FROM assistant_extension_grants
			WHERE ($1 = '' OR extension_id = $1)
			GROUP BY extension_id
		) g USING (extension_id)
		WHERE ($1 = '' OR extension_id = $1)`, extension)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ExtensionTrust{}
	for rows.Next() {
		var t ExtensionTrust
		var updated time.Time
		if err := rows.Scan(&t.Extension, &t.Trust, &updated, &t.Categories); err != nil {
			return nil, err
		}
		// PostgreSQL text cannot contain NUL. Include the state so legacy writes and grant-only rows have a revision too.
		state := fmt.Sprintf("%d\x00%s\x00%s", updated.UnixMicro(), t.Trust, strings.Join(t.Categories, "\x00"))
		t.Revision = fmt.Sprintf("%x", sha256.Sum256([]byte(state)))
		out[t.Extension] = t
	}
	return out, rows.Err()
}

// ForgetExtensionTrust drops extension's trust and grants (it was removed).
func (d *DB) ForgetExtensionTrust(ctx context.Context, extension string) error {
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		return forgetExtensionTrust(ctx, tx, extension)
	})
}

func forgetExtensionTrust(ctx context.Context, tx pgx.Tx, extension string) error {
	if err := lockExtensionTrust(ctx, tx, extension); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM assistant_extension_grants WHERE extension_id = $1`, extension); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM assistant_extension_trust WHERE extension_id = $1`, extension)
	return err
}

// ReplaceExtensionTrust checks the revision under the same lock as writes. Legacy clients with no revision can
// only narrow permissions: no promotion to owner and no new category, including for a current owner or an
// extension with no stored trust. Categories are checked even for owners because they survive a later downgrade.
func (d *DB) ReplaceExtensionTrust(ctx context.Context, extension, trust string, cats []string, by string, expected *string) (ExtensionTrust, error) {
	return d.commitExtensionTrust(ctx, extension, by, func(current ExtensionTrust) (ExtensionTrust, error) {
		if expected != nil {
			if *expected != current.Revision {
				return current, ErrExtensionTrustMoved
			}
		} else if (trust == "owner" && current.Trust != "owner") ||
			slices.ContainsFunc(cats, func(cat string) bool { return !slices.Contains(current.Categories, cat) }) {
			return current, ErrExtensionTrustMoved
		}
		return ExtensionTrust{Trust: trust, Categories: cats}, nil
	})
}

// SetExtensionGrant sets one category to the requested state and preserves the trust level and all other categories.
func (d *DB) SetExtensionGrant(ctx context.Context, extension, category string, granted bool, by string) (ExtensionTrust, error) {
	return d.commitExtensionTrust(ctx, extension, by, func(current ExtensionTrust) (ExtensionTrust, error) {
		index := slices.Index(current.Categories, category)
		if (index >= 0) == granted {
			return current, nil
		}
		next := current
		next.Categories = slices.Clone(current.Categories)
		if granted {
			next.Categories = append(next.Categories, category)
		} else {
			next.Categories = slices.Delete(next.Categories, index, index+1)
		}
		if next.Trust == "" {
			next.Trust = "third_party"
		}
		return next, nil
	})
}

// commitExtensionTrust returns the committed state, or the current state on a revision conflict.
func (d *DB) commitExtensionTrust(ctx context.Context, extension, by string, edit func(ExtensionTrust) (ExtensionTrust, error)) (ExtensionTrust, error) {
	if extension == "" {
		return ExtensionTrust{}, errors.New("extension trust: no extension")
	}
	var state ExtensionTrust
	err := d.Transaction(ctx, func(tx pgx.Tx) error {
		if err := lockExtensionTrust(ctx, tx, extension); err != nil {
			return err
		}
		all, err := extensionTrusts(ctx, tx, extension)
		if err != nil {
			return err
		}
		var found bool
		state, found = all[extension]
		if !found {
			state = ExtensionTrust{Extension: extension, Revision: DefaultExtensionTrustRevision}
		}
		next, err := edit(state)
		if err != nil || (next.Trust == state.Trust && slices.Equal(next.Categories, state.Categories)) {
			return err
		}
		cats := next.Categories
		if cats == nil {
			cats = []string{} // NULL would match no row to delete
		}
		if _, err := tx.Exec(ctx, `INSERT INTO assistant_extension_trust (extension_id, trust, updated_at)
			VALUES ($1, $2, clock_timestamp())
			ON CONFLICT (extension_id) DO UPDATE SET trust = EXCLUDED.trust,
				updated_at = GREATEST(EXCLUDED.updated_at, assistant_extension_trust.updated_at + interval '1 microsecond')`,
			extension, next.Trust); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM assistant_extension_grants WHERE extension_id = $1 AND NOT (category = ANY($2::text[]))`,
			extension, cats); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO assistant_extension_grants (extension_id, category, granted_by)
			SELECT $1, c, $3 FROM unnest($2::text[]) AS c ON CONFLICT (extension_id, category) DO NOTHING`, extension, cats, by); err != nil {
			return err
		}
		all, err = extensionTrusts(ctx, tx, extension)
		state = all[extension]
		return err
	})
	return state, err
}

// Serialize all writers, including first edits and removal where there may be no trust row to lock.
func lockExtensionTrust(ctx context.Context, tx pgx.Tx, extension string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "extension_trust:"+extension)
	return err
}
