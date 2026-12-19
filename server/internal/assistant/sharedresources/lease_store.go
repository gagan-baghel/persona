package sharedresources

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	rq "github.com/nwverse/persona/server/internal/resourcequeue"
)

// leaseBook belongs to one transaction. Runners need recent results for deduplication. A lane
// needs only active rows and the exact lease a caller may be trying to return after expiry.
type leaseBook struct {
	resource string
	rows     []rq.Lease
	original map[string]string
	held     map[string]bool
}

func lockLeases(ctx context.Context, tx pgx.Tx, resource string, recent bool, lookup string) (*leaseBook, error) {
	book := &leaseBook{resource: resource, original: map[string]string{}, held: map[string]bool{}}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "resource:"+resource); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT body FROM resource_leases WHERE resource=$1 AND (state IN ('queued','granted') OR ($2 AND updated_at > now()-interval '12 hours') OR id=$3) ORDER BY seq`, resource, recent, lookup)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return nil, err
		}
		var l rq.Lease
		if err := json.Unmarshal(raw, &l); err != nil {
			rows.Close()
			return nil, err
		}
		book.rows = append(book.rows, l)
		canonical, e := json.Marshal(l)
		if e != nil {
			rows.Close()
			return nil, e
		}
		book.original[l.ID] = string(canonical)
		book.held[l.ID] = l.State == "granted"
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return book, nil
}

func (b *leaseBook) save(ctx context.Context, tx pgx.Tx) error {
	leases := b.rows
	// Request order and grant order differ under priority. A durable sequence fences grants in grant order,
	// including after the recent-result window was pruned from this transaction's read.
	for i := range leases {
		l := &leases[i]
		if l.State == "granted" && !b.held[l.ID] {
			if err := tx.QueryRow(ctx, `SELECT nextval('resource_fence_tokens')`).Scan(&l.Token); err != nil {
				return err
			}
		}
	}
	// Status polling does not rewrite unchanged leases or their retained result logs.
	updates := map[string][]byte{}
	for _, l := range leases {
		body, e := json.Marshal(l)
		if e != nil {
			return e
		}
		if b.original[l.ID] != string(body) {
			updates[l.ID] = body
		}
	}
	// Expire old active rows before inserting replacements, preserving the partial unique index.
	for _, l := range leases {
		if updates[l.ID] != nil && b.original[l.ID] != "" && l.State != "queued" && l.State != "granted" {
			if _, err := tx.Exec(ctx, `UPDATE resource_leases SET state=$2 WHERE id=$1`, l.ID, l.State); err != nil {
				return err
			}
		}
	}
	for _, l := range leases {
		body, changed := updates[l.ID]
		if !changed {
			continue
		}
		if tag, e := tx.Exec(ctx, `INSERT INTO resource_leases(id,resource,seq,state,dedupe_key,body) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(id) DO UPDATE SET state=EXCLUDED.state,body=EXCLUDED.body,updated_at=CASE WHEN resource_leases.body IS DISTINCT FROM EXCLUDED.body THEN now() ELSE resource_leases.updated_at END WHERE resource_leases.resource=EXCLUDED.resource AND resource_leases.dedupe_key=EXCLUDED.dedupe_key`, l.ID, b.resource, l.Seq, l.State, l.Key, body); e != nil {
			return e
		} else if tag.RowsAffected() != 1 {
			return errors.New("request ID already belongs to another key")
		}
	}
	return nil
}
