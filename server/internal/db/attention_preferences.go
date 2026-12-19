package db

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

// SettingsWithAttentionDigest reads the profile and its optional digest override in one snapshot.
func (d *DB) SettingsWithAttentionDigest(ctx context.Context, key string, out any) (*int, error) {
	var profile []byte
	var minutes *int
	err := d.pool.QueryRow(ctx, `SELECT (SELECT value FROM settings WHERE key = $1),
		(SELECT digest_window_minutes FROM tw_attention_prefs WHERE singleton)`, key).Scan(&profile, &minutes)
	if err == nil && profile != nil {
		err = json.Unmarshal(profile, out)
	}
	return minutes, err
}

// SettingsPairWithAttentionDigest reads both settings and the optional digest under one statement snapshot.
// Missing rows leave the caller's zero values intact; a read never inserts either row.
func (d *DB) SettingsPairWithAttentionDigest(ctx context.Context, profileKey, companionKey string, profile, companion any) (*int, error) {
	var p, c []byte
	var minutes *int
	err := d.pool.QueryRow(ctx, `SELECT (SELECT value FROM settings WHERE key=$1),
		(SELECT value FROM settings WHERE key=$2), (SELECT digest_window_minutes FROM tw_attention_prefs WHERE singleton)`, profileKey, companionKey).Scan(&p, &c, &minutes)
	if err == nil && p != nil {
		err = json.Unmarshal(p, profile)
	}
	if err == nil && c != nil {
		err = json.Unmarshal(c, companion)
	}
	return minutes, err
}

// SettingsWithAttentionDigestRevision also returns the profile's row revision from the same snapshot.
// Either row may be absent: revision zero and a nil digest are independent.
func (d *DB) SettingsWithAttentionDigestRevision(ctx context.Context, key string, out any) (revision int64, digest *int, err error) {
	if d.sets == HubSet {
		return 0, nil, errors.New("setting revision requires a manager database")
	}
	var profile []byte
	err = d.pool.QueryRow(ctx, `SELECT s.value, COALESCE(s.revision, 0), p.digest_window_minutes
		FROM (VALUES ($1::text)) AS k(key)
		LEFT JOIN `+d.settingsTable()+` AS s USING (key)
		LEFT JOIN tw_attention_prefs AS p ON p.singleton`, key).Scan(&profile, &revision, &digest)
	if err == nil && profile != nil {
		err = json.Unmarshal(profile, out)
	}
	return revision, digest, err
}

// PutAttentionDigest is the single write of a standalone digest preference.
func (d *DB) PutAttentionDigest(ctx context.Context, minutes int) error {
	return putAttentionDigest(ctx, d.pool, minutes)
}

// PutSettingsWithAttentionDigest keeps a compatibility request that edits several settings atomic.
func (d *DB) PutSettingsWithAttentionDigest(ctx context.Context, profile map[string]any, minutes int) error {
	keys, values, err := encodeSettings(profile)
	if err != nil {
		return err
	}
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		if err := putSettings(ctx, tx, "settings", keys, values); err != nil {
			return err
		}
		return putAttentionDigest(ctx, tx, minutes)
	})
}

// CompareSettingsWithAttentionDigest commits the digest override only with the checked settings edit.
func (d *DB) CompareSettingsWithAttentionDigest(ctx context.Context, expected map[string]int64, values map[string]any, minutes int) (bool, error) {
	_, saved, err := d.compareSettingsRevisions(ctx, expected, values, func(tx pgx.Tx) error {
		return putAttentionDigest(ctx, tx, minutes)
	})
	return saved, err
}

func putAttentionDigest(ctx context.Context, q execer, minutes int) error {
	_, err := q.Exec(ctx, `INSERT INTO tw_attention_prefs (singleton, digest_window_minutes) VALUES (true, $1)
		ON CONFLICT (singleton) DO UPDATE SET digest_window_minutes = EXCLUDED.digest_window_minutes`, minutes)
	return err
}
