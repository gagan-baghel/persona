package db

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
)

// These quotas govern live requests, not Seed.Put calls or durable business
// evidence. A failed batch may neither publish its prefix nor evict a receipt.
func TestExtensionStorageImportRequestLimits(t *testing.T) {
	d := open(t)
	row, scope := storageFixture(t, d, "fixture-import-limits")
	cleanupStorageFixture(t, d, row.ID)
	initial := dbQueueRenewAcceptanceInitial(t)
	now := time.Unix(1800000000, 0)
	call := func(ops []storage.Operation, want error) {
		t.Helper()
		var before json.RawMessage
		var rev int64
		if want != nil {
			_, before, rev = dbQueueRenewAcceptanceState(t, d, row.ID)
		}
		tx := storage.Transaction{RequestID: storage.NewRequestID(now), Operations: ops}
		_, err := dbQueueRenewAcceptanceCall(t, d, scope, initial, "storage.transaction", tx, now)
		if !errors.Is(err, want) {
			t.Fatalf("%d operations: got %v, want %v", len(ops), err, want)
		}
		scope.Start = false
		if want != nil {
			_, after, next := dbQueueRenewAcceptanceState(t, d, row.ID)
			if next != rev || !bytes.Equal(before, after) {
				t.Fatal("rejection changed the persisted archive or receipt ledger")
			}
		}
	}
	const queue = "queue/reminders"
	batch := func(start, n int) []storage.Operation {
		ops := make([]storage.Operation, n)
		for i := range ops {
			ops[i] = storage.Operation{Kind: "enqueue", Key: queue, Dedup: fmt.Sprintf("item-%d", start+i)}
		}
		return ops
	}
	call(batch(0, 32), nil)
	call(batch(32, 33), storage.ErrInvalid)
	for i := 32; i < 128; i += 32 {
		call(batch(i, 32), nil)
	}
	call(batch(128, 1), storage.ErrQuota)
	full, _, _ := dbQueueRenewAcceptanceState(t, d, row.ID)
	if len(full.Queues[queue]) != 128 || len(full.Receipts) != 4 {
		t.Fatal("unexpected job or receipt count")
	}
	t.Log("jobs 128/128, job 129 refused. Operations 32/32, batch of 33 refused")

	put := []storage.Operation{{Kind: "put", Key: "state/cursor", Data: "eA=="}}
	for i := 4; i < 256; i++ {
		call(put, nil)
	}
	full, raw, _ := dbQueueRenewAcceptanceState(t, d, row.ID)
	if len(full.Receipts) != 256 {
		t.Fatal("missing live receipts")
	}
	t.Logf("live receipts %d/%d, entries %d, blobs %d, state_bytes %d", len(full.Receipts), storage.ReceiptsMost, len(full.Entries), len(full.Blobs), len(raw))
	now = now.Add(5 * time.Minute)
	call(put, storage.ErrQuota)
	t.Log("live receipts 257 > 256 (+1) at five minutes")
	now = now.Add(time.Millisecond)
	call(put, nil)
	fresh, _, _ := dbQueueRenewAcceptanceState(t, d, row.ID)
	if len(fresh.Receipts) != 1 || len(fresh.Queues[queue]) != 128 {
		t.Fatal("expiry lost jobs or kept expired receipts")
	}

	// Base64 plus the request envelope exceeds 256 KiB on page three,
	// well before reaching the operation count limit.
	page := base64.StdEncoding.EncodeToString(make([]byte, storage.ValueMost))
	pages := []storage.Operation{
		{Kind: "put", Key: "state/a", Data: page},
		{Kind: "put", Key: "state/b", Data: page},
		{Kind: "put", Key: "state/c", Data: page},
	}
	call(pages[:2], nil)
	call(pages, storage.ErrInvalid)
}

// Isolate the DB's document checks from the 8 MiB business payload limit.
// JSONB inserts a space after the colon when it stores the object.
func TestExtensionStorageDocumentBoundary(t *testing.T) {
	d := open(t)
	row, scope := storageFixture(t, d, "fixture-document-limit")
	cleanupStorageFixture(t, d, row.ID)
	store := func(prefix string, size int) error {
		raw := json.RawMessage(prefix + strings.Repeat("x", size-len(prefix)-2) + `"}`)
		_, err := d.ExtensionStorage(t.Context(), scope, fixtureInitial(), func(json.RawMessage, string) (json.RawMessage, any, bool, error) {
			return raw, nil, true, nil
		})
		return err
	}
	const limit = 12 << 20
	if err := store(`{"value": "`, limit); err != nil {
		t.Fatal(err)
	}
	scope.Start = false
	if err := store(`{"value": "`, limit+1); !errors.Is(err, storage.ErrQuota) {
		t.Fatalf("oversized update: %v", err)
	}
	var pgErr *pgconn.PgError
	if err := store(`{"value":"`, limit); !errors.As(err, &pgErr) || pgErr.ConstraintName != "extension_storage_spaces_state_bytes_check" {
		t.Fatalf("JSONB expansion: %v", err)
	}
	var n, rev int
	if err := d.QueryRow(t.Context(), `SELECT state_bytes,revision FROM extension_storage_spaces WHERE plugin=$1`, row.ID).Scan(&n, &rev); err != nil || n != limit || rev != 1 {
		t.Fatalf("expected original document: %d bytes, revision %d, %v", n, rev, err)
	}
}
