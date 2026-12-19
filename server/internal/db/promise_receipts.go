package db

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/jackc/pgx/v5"
)

// PromiseMatch describes one successful durable action. All references are
// digests. Categories are preferences for matching short tool titles.
type PromiseMatch struct {
	key               string
	exact, categories []string
}

func NewPromiseMatch(key string, exact, categories []string) PromiseMatch {
	return PromiseMatch{key: key, exact: exact, categories: categories}
}

// ApplyPromiseReceipts requires the logical conversation ID, never a physical
// segment ID. The session is a lookup parameter only. Space supervisors never
// retain a category, even when the application directory was unavailable.
func (d *DB) ApplyPromiseReceipts(ctx context.Context, scope, session string, pending map[string]string, resolved []string, actions ...PromiseMatch) error {
	lease := d.WriterLease()
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		if err := d.checkWriterLeaseTx(ctx, tx, lease); err != nil {
			return err
		}
		// Serialize inserts and trimming even when two writers see an empty scope.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "promise_receipts/"+scope); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM promise_receipts WHERE scope_hash=$1 AND (created_at<=now()-interval '168 hours' OR fingerprint=ANY($2))`, scope, resolved); err != nil {
			return err
		}
		if len(actions) > 0 {
			if err := d.matchPromiseActions(ctx, tx, scope, actions); err != nil {
				return err
			}
		}
		if len(pending) > 0 {
			hashes, labels := make([]string, 0, len(pending)), make([]string, 0, len(pending))
			for hash, label := range pending {
				hashes = append(hashes, hash)
				labels = append(labels, label)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO promise_receipts(scope_hash,fingerprint,pending,action_summary)
 SELECT $1,h,1,CASE WHEN EXISTS(SELECT FROM assistant_supervisors WHERE conversation_id=$2 AND scope='space') THEN '' ELSE label END
 FROM unnest($3::text[], $4::text[]) AS items(h,label)
 ON CONFLICT (scope_hash,fingerprint) DO NOTHING`, scope, session, hashes, labels); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `DELETE FROM promise_receipts WHERE scope_hash=$1 AND fingerprint IN
 (SELECT fingerprint FROM promise_receipts WHERE scope_hash=$1 ORDER BY created_at DESC,fingerprint ASC OFFSET 32)`, scope)
		return err
	})
}

// Match existing receipts before inserting new ones. A duplicate turn cannot
// spend the same action twice, even across a restart. Remember only digests of
// recent successful matches, in the same transaction as their removal.
func (d *DB) matchPromiseActions(ctx context.Context, tx pgx.Tx, scope string, actions []PromiseMatch) error {
	var hashes, labels []string
	if err := tx.QueryRow(ctx, `SELECT array_agg(fingerprint ORDER BY created_at DESC,fingerprint),
 array_agg(action_summary ORDER BY created_at DESC,fingerprint)
 FROM promise_receipts WHERE scope_hash=$1`, scope).Scan(&hashes, &labels); err != nil || len(hashes) == 0 {
		return err
	}
	var remove []string
	_, err := d.updateSettingTx(ctx, tx, "assistant.promise_check_applied."+scope, func(raw json.RawMessage) (json.RawMessage, error) {
		var applied []string
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &applied); err != nil {
				return nil, err
			}
		}
		for _, a := range actions {
			if slices.Contains(applied, a.key) {
				continue
			}
			index := -1
			for i, h := range hashes {
				if h != "" && slices.Contains(a.exact, h) {
					index = i
					break
				}
			}
			if index < 0 {
				for _, label := range a.categories {
					if label != "" {
						index = slices.Index(labels, label)
					}
					if index >= 0 {
						break
					}
				}
			}
			if index < 0 {
				continue
			}
			remove = append(remove, hashes[index])
			hashes[index], labels[index] = "", ""
			applied = append(applied, a.key)
		}
		if len(remove) == 0 {
			return nil, nil
		}
		return json.Marshal(applied[max(0, len(applied)-64):])
	})
	if err != nil || len(remove) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM promise_receipts WHERE scope_hash=$1 AND fingerprint=ANY($2)`, scope, remove)
	return err
}

// Sweep abandoned conversations too. Reads always exclude expired receipts,
// including before the first periodic cleanup after a restart.
func (d *DB) ExpirePromiseReceipts(ctx context.Context) error {
	lease := d.WriterLease()
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		if err := d.checkWriterLeaseTx(ctx, tx, lease); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM promise_receipts WHERE created_at<=now()-interval '168 hours'`)
		return err
	})
}

func (d *DB) PromiseReceipts(ctx context.Context, scope string) (int, []string, []string, error) {
	var count int
	var ids, labels []string
	err := d.QueryRow(ctx, `SELECT COALESCE(max(total),0),array_agg(left(fingerprint,12) ORDER BY created_at DESC,fingerprint),
 array_agg(action_summary ORDER BY created_at DESC,fingerprint)
 FROM (SELECT fingerprint,created_at,action_summary,count(*) OVER () AS total FROM promise_receipts
 WHERE scope_hash=$1 AND created_at>now()-interval '168 hours' ORDER BY created_at DESC,fingerprint ASC LIMIT 6) r`, scope).Scan(&count, &ids, &labels)
	return count, ids, labels, err
}
