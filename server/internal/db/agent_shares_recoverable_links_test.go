package db

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/secretkey"
)

func TestAgentShareRecoverableLinksMigrationOnExistingRows(t *testing.T) {
	url := migratedDatabase(t, ManagerSet)
	ctx := context.Background()

	// Roll back only the recoverable-links migration to reproduce an existing
	// pre-migration database with hash-only agent_shares rows.
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const migrationName = "20261207174225_agent_share_recoverable_links.sql"
	if _, err := conn.Exec(ctx, `ALTER TABLE agent_shares DROP COLUMN token_sealed, DROP COLUMN secondary_token_hash`); err != nil {
		_ = conn.Close(ctx)
		t.Fatalf("drop new columns: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM schema_migrations WHERE name = $1`, migrationName); err != nil {
		_ = conn.Close(ctx)
		t.Fatalf("delete migration row: %v", err)
	}

	legacyHash := strings.Repeat("a", 64)
	legacySecondRowHash := strings.Repeat("b", 64)
	expires := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Microsecond)
	if _, err := conn.Exec(ctx,
		`INSERT INTO agent_shares(id, issuer, subject, machine, session_id, token_hash, target_kind, expires_at, live, active, header, body)
		 VALUES($1, $2, $3::uuid, $4, $5, $6, 'agent', $7, false, true, '{}'::jsonb, '{}'::jsonb),
		       ($8, $2, $3::uuid, $4, $5, $9, 'agent', $7, false, true, '{}'::jsonb, '{}'::jsonb)`,
		"legacy-share-1", "issuer-mig", "10000000-0000-4000-8000-000000000011", "machine-1", "session-1", legacyHash, expires,
		"legacy-share-2", legacySecondRowHash,
	); err != nil {
		_ = conn.Close(ctx)
		t.Fatalf("insert pre-migration rows: %v", err)
	}
	if err := conn.Close(ctx); err != nil {
		t.Fatal(err)
	}

	// Re-open runs the migration on top of the existing rows.
	d, err := Open(ctx, url, ManagerSet)
	if err != nil {
		t.Fatalf("open with migration on existing rows: %v", err)
	}
	defer d.Close()

	oldKey, nextKey := mustKey(t), mustKey(t)
	sealedAdditional := mustSeal(t, oldKey, "synthetic-additional-token")
	secondaryHash := strings.Repeat("c", 64)

	if err := d.ShareTransaction(ctx, func(tx *ShareTx) error {
		row, err := tx.Share("legacy-share-1")
		if err != nil {
			return err
		}
		if row.Hash != legacyHash || row.SecondaryHash != "" || row.TokenSealed != "" {
			t.Fatalf("migrated legacy row mismatch: hash=%q secondary=%q sealed=%q", row.Hash, row.SecondaryHash, row.TokenSealed)
		}
		// Issue an additional token on the existing legacy row while keeping token_hash intact.
		row.SecondaryHash = secondaryHash
		row.TokenSealed = sealedAdditional
		row.Header = json.RawMessage(`{"ok":true}`)
		row.Body = json.RawMessage(`{"ok":true}`)
		if err := tx.SaveShare(row); err != nil {
			return err
		}
		// Both the original hash and the secondary hash resolve to the same share.
		byOrig, err := tx.ByHash(legacyHash)
		if err != nil {
			return err
		}
		bySec, err := tx.ByHash(secondaryHash)
		if err != nil {
			return err
		}
		if byOrig.ID != "legacy-share-1" || bySec.ID != "legacy-share-1" || byOrig.Hash != legacyHash || byOrig.SecondaryHash != secondaryHash {
			t.Fatalf("ByHash resolution mismatch: orig=%+v sec=%+v", byOrig, bySec)
		}
		// ShareHeaders exposes TokenSealed for owner recovery.
		headers, err := tx.ShareHeaders("issuer-mig", "10000000-0000-4000-8000-000000000011")
		if err != nil {
			return err
		}
		if len(headers) != 2 {
			t.Fatalf("ShareHeaders count = %d, want 2", len(headers))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// AdminShareHeaders must never load token_hash, secondary_token_hash, or token_sealed.
	adminRows, err := d.AdminShareHeaders(ctx, "issuer-mig")
	if err != nil {
		t.Fatal(err)
	}
	if len(adminRows) != 2 {
		t.Fatalf("AdminShareHeaders count = %d, want 2", len(adminRows))
	}
	for _, r := range adminRows {
		if r.Hash != "" || r.SecondaryHash != "" || r.TokenSealed != "" || len(r.Body) != 0 {
			t.Fatalf("AdminShareHeaders leaked token or body fields: %+v", r)
		}
	}

	// Key rotation (ResealSecrets) must re-seal agent_shares.token_sealed and skip empty legacy rows.
	rep, err := d.ResealSecrets(ctx, reseal(nextKey, oldKey), "", &SealingKey{
		Fingerprint: secretkey.Fingerprint(nextKey),
		Previous:    secretkey.Fingerprint(oldKey),
	})
	if err != nil {
		t.Fatalf("ResealSecrets: %v", err)
	}
	if rep.Resealed != 1 || rep.Kept != 0 || len(rep.Unreadable) != 0 {
		t.Fatalf("ResealSecrets report = %+v, want Resealed=1 Kept=0 Unreadable=[]", rep)
	}
	var resealed, emptyLegacy string
	if err := d.pool.QueryRow(ctx, `SELECT token_sealed FROM agent_shares WHERE id = 'legacy-share-1'`).Scan(&resealed); err != nil {
		t.Fatal(err)
	}
	if err := d.pool.QueryRow(ctx, `SELECT token_sealed FROM agent_shares WHERE id = 'legacy-share-2'`).Scan(&emptyLegacy); err != nil {
		t.Fatal(err)
	}
	if emptyLegacy != "" {
		t.Fatalf("empty legacy row modified: %q", emptyLegacy)
	}
	if plain, err := secretkey.OpenWith(nextKey, resealed); err != nil || plain != "synthetic-additional-token" {
		t.Fatalf("resealed token_sealed = (%q, %v), want synthetic-additional-token", plain, err)
	}
	if _, err := secretkey.OpenWith(oldKey, resealed); err == nil {
		t.Fatal("resealed token_sealed still opens with old key")
	}
}
