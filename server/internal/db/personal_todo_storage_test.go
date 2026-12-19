package db_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
)

// Synthetic histories exercise the migrated schema. These are repeatable size
// distributions, not estimates of how many users fit.
const todoHistorySQL = `
	INSERT INTO todos(id,title,notes,item_type,created_at,updated_at,done_at,due_at)
	SELECT 'item-' || lpad(n::text,5,'0'), 'Read chapter ' || n,
		repeat(chr(233),CASE WHEN mod(n,32)=0 THEN 2048 ELSE mod(n,64) END),
		CASE WHEN mod(n,5)<>0 THEN 'personal' END, 'epoch','epoch',
		CASE WHEN mod(n,3)<>0 THEN 'epoch'::timestamptz END,
		CASE WHEN mod(n,4)=0 THEN 'epoch'::timestamptz END
	FROM generate_series(1,%d) n;
	INSERT INTO pt_items(todo_id,section,checklist,material_receipts)
	SELECT id,'Books','[{"id":"step","title":"Review"}]',
		'{"doc":{"url":"https://example.com/report","canonical_ref":"doc"}}'
	FROM todos WHERE mod(right(id,5)::int,2)=0;
	INSERT INTO todo_imports(source,external_id,todo_id,fingerprint,created_at,updated_at)
	SELECT 'reminders',id,id,'0123456789abcdef.0123456789abcdef.0123456789abcdef','epoch','epoch'
	FROM todos WHERE mod(right(id,5)::int,4)=0;
	INSERT INTO todo_source_keys(scope,source,source_key,todo_id)
	SELECT 'owner','example',id,id FROM todos WHERE mod(right(id,5)::int,8)=0;
	INSERT INTO assistant_external_bindings(id,external_ref,target_kind,target_id)
	SELECT id,jsonb_build_object('provider','example','key',id),'todo',id FROM todos WHERE mod(right(id,5)::int,8)=0;
	INSERT INTO pt_handoff_receipts(todo_id,op,machine_id,session_id,kind,title,recorded_at)
	SELECT id,md5(id)::uuid,'box','session','agent',title,CASE WHEN mod(right(id,5)::int,32)=0 THEN 'epoch'::timestamptz END
	FROM todos WHERE mod(right(id,5)::int,16)=0;`

type todoBundle struct {
	line                      string
	items, receipts, bindings int
}

type todoHistory struct {
	rows   []todoBundle
	images []db.TodoImage
}

// Preserve every tagged A-P02 row, including unbound imports and deleted
// source claims. A line is one whole owner group, never a display projection.
func readTodoHistory(t *testing.T, d *db.DB) todoHistory {
	t.Helper()
	ids, problems := personalTodoInventory(t, d)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	ctx := t.Context()
	var h todoHistory
	err := db.ReadSnapshot(ctx, d, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, personalTodoRecords+`
			, owned AS (
				SELECT *, CASE WHEN kind='todos' THEN owner ELSE coalesce(payload->>'todo_id',payload->>'todo_target') END AS item,
					CASE WHEN kind='todo_imports' AND payload->>'todo_id' IS NULL THEN owner END AS tombstone
				FROM records
			)
			SELECT jsonb_agg(jsonb_build_array(kind,payload) ORDER BY kind,payload)::text,
				count(*) FILTER (WHERE kind='todos'),
				count(*) FILTER (WHERE kind IN ('pt_handoff_receipts','todo_imports','todo_source_keys'))
					+ sum(CASE WHEN kind='pt_items' THEN (SELECT count(*) FROM jsonb_object_keys(payload->'material_receipts')) ELSE 0 END),
				count(*) FILTER (WHERE kind='assistant_external_bindings')
			FROM owned GROUP BY item,tombstone ORDER BY item,tombstone`, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var row todoBundle
			if err := rows.Scan(&row.line, &row.items, &row.receipts, &row.bindings); err != nil {
				return err
			}
			h.rows = append(h.rows, row)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	var owners []string
	if err := d.QueryRow(ctx, `SELECT ARRAY(SELECT DISTINCT todo_id FROM todo_images WHERE todo_id=ANY($1) ORDER BY todo_id)`, ids).Scan(&owners); err != nil {
		t.Fatal(err)
	}
	for _, id := range owners {
		images, err := d.TodoImageContents(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		h.images = append(h.images, images...)
	}
	return h
}

func pageKey(i int) string  { return fmt.Sprintf("state/%04d", i) }
func imageKey(i int) string { return fmt.Sprintf("media/%04d", i) }

// A limit of one forces one entry per group. Never split or discard an
// oversized line. Seed.Put must reject it even on the last page.
func todoPages(rows []todoBundle, limit int) [][]byte {
	var pages [][]byte
	var page []byte
	for _, r := range rows {
		if len(page) > 0 && len(page)+1+len(r.line) > limit {
			pages = append(pages, page)
			page = nil
		}
		if len(page) > 0 {
			page = append(page, '\n')
		}
		page = append(page, r.line...)
	}
	if len(page) > 0 {
		pages = append(pages, page)
	}
	return pages
}

type todoImageRef struct {
	Owner, ID, Handle string
	Size              int
}

func todoJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Measure the entire proposed seed even when a Put or Blob fails early.
// The size model uses the real JSON envelope with empty base64 strings plus
// their exact encoded lengths. Only Seed.Encode can supply import bytes.
func (h todoHistory) seed(t *testing.T, grant *extension.StoragePermission, limit int) (json.RawMessage, []string, error) {
	t.Helper()
	seed := storage.NewSeed(grant)
	model := storage.NewState()
	var first error
	var data, encoded, largest int
	put := func(key string, value []byte) {
		if err := seed.Put(key, value); err != nil && first == nil {
			first = err
		}
		rev := rand.Text()
		model.Entries[key] = storage.Entry{Revision: rev}
		data += len(key) + len(rev) + len(value)
		encoded += base64.StdEncoding.EncodedLen(len(value))
		largest = max(largest, len(value))
	}
	for i, page := range todoPages(h.rows, limit) {
		put(pageKey(i), page)
	}
	for i, image := range h.images {
		key := imageKey(i)
		handle, err := seed.Blob(key, image.Data)
		if err != nil {
			if first == nil {
				first = err
			}
			handle = rand.Text() // account for the missing handle in the rejected proposal
		}
		blob := &storage.Blob{Key: key, Bytes: len(image.Data), Complete: true}
		for chunk := range slices.Chunk(image.Data, storage.ChunkMost) {
			blob.Chunks = append(blob.Chunks, "")
			encoded += base64.StdEncoding.EncodedLen(len(chunk))
		}
		model.Blobs[handle] = blob
		data += len(key) + len(handle) + len(image.Data)
		put(key, todoJSON(t, todoImageRef{image.TodoID, image.ID, handle, len(image.Data)}))
	}
	encoded += len(todoJSON(t, model))
	var items, receipts, bindings int
	for _, row := range h.rows {
		items += row.items
		receipts += row.receipts
		bindings += row.bindings
	}
	t.Logf("todos=%d durable_receipts=%d external_bindings=%d replay_receipts=0/%d", items, receipts, bindings, storage.ReceiptsMost)
	t.Logf("entries=%d/%d largest=%d/%d data=%d/%d encoded=%d/%d blobs=%d/%d",
		len(model.Entries), storage.EntriesMost, largest, storage.ValueMost, data, storage.DataMost,
		encoded, storage.DocumentMost, len(model.Blobs), storage.BlobsMost)
	var gaps []string
	for _, q := range []struct {
		name        string
		used, limit int
	}{
		{"entries", len(model.Entries), storage.EntriesMost}, {"value", largest, storage.ValueMost},
		{"data", data, storage.DataMost}, {"document", encoded, storage.DocumentMost}, {"blobs", len(model.Blobs), storage.BlobsMost},
	} {
		if q.used > q.limit {
			gaps = append(gaps, q.name)
			t.Logf("%s %d > %d (+%d)", q.name, q.used, q.limit, q.used-q.limit)
		}
	}
	if first != nil {
		return nil, gaps, first
	}
	raw, err := seed.Encode()
	if err == nil && len(raw) != encoded {
		t.Fatalf("seed encoded %d bytes, measured %d", len(raw), encoded)
	}
	return raw, gaps, err
}

func (h todoHistory) verify(t *testing.T, d *db.DB, scope storage.Scope) {
	t.Helper()
	var raw json.RawMessage
	var size int
	if err := d.QueryRow(t.Context(), `SELECT state,state_bytes FROM extension_storage_spaces WHERE plugin=$1 AND NOT retained`, scope.Plugin).Scan(&raw, &size); err != nil {
		t.Fatal(err)
	}
	t.Logf("PostgreSQL state_bytes=%d", size)
	var state storage.State
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	if err := state.Validate(); err != nil {
		t.Fatal(err)
	}
	if size != len(raw) || size > storage.DocumentMost || len(state.Blobs) != len(h.images) || len(state.Receipts) != 0 || len(state.Queues) != 0 {
		t.Fatal("unexpected archive size or overhead")
	}
	var lines []string
	for i := 0; i < len(state.Entries)-len(h.images); i++ {
		page, err := state.ReadArchive(scope.Granted, pageKey(i), nil)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, strings.Split(string(page), "\n")...)
	}
	if len(lines) != len(h.rows) {
		t.Fatalf("read %d groups, want %d", len(lines), len(h.rows))
	}
	for i, row := range h.rows {
		if row.line != lines[i] {
			t.Fatalf("changed group %d", i)
		}
	}
	for i, image := range h.images {
		data, err := state.ReadArchive(scope.Granted, imageKey(i), func(value []byte) (string, int, error) {
			var ref todoImageRef
			if json.Unmarshal(value, &ref) != nil || ref.Owner != image.TodoID || ref.ID != image.ID || ref.Handle == "" {
				return "", 0, storage.ErrCorrupt
			}
			return ref.Handle, ref.Size, nil
		})
		if err != nil || !bytes.Equal(data, image.Data) {
			t.Fatalf("changed image %d: %v", i, err)
		}
	}
}

func todoStorageDB(t *testing.T, url string) *db.DB {
	t.Helper()
	d, err := db.Attach(t.Context(), url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func (h todoHistory) importInto(t *testing.T, d *db.DB, scope storage.Scope, limit int, want ...string) {
	t.Helper()
	initial := todoJSON(t, storage.NewState())
	raw, gaps, seedErr := h.seed(t, scope.Granted, limit)
	if !slices.Equal(gaps, want) {
		t.Fatalf("quota findings %v, want %v", gaps, want)
	}
	_, err := d.ExtensionStorage(t.Context(), scope, initial, func(current json.RawMessage, _ string) (json.RawMessage, any, bool, error) {
		if !bytes.Equal(current, initial) {
			return nil, nil, false, storage.ErrConflict
		}
		return raw, nil, seedErr == nil, seedErr
	})
	if len(want) > 0 {
		if raw != nil || !errors.Is(err, storage.ErrQuota) {
			t.Fatalf("expected rejection without seed, got %d bytes, %v", len(raw), err)
		}
		var n int
		if err := d.QueryRow(t.Context(), `SELECT count(*) FROM extension_storage_spaces WHERE extension_key=$1`, scope.PublicID).Scan(&n); err != nil || n != 0 {
			t.Fatalf("partial import: %d spaces, %v", n, err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	h.verify(t, d, scope)
}

// Locate the first oversized prefix using only the page and metadata lengths.
// Exercise both sides with independent installs and the actual Seed encoder.
func TestPersonalTodoStorageCapacity(t *testing.T) {
	d := todoStorageDB(t, db.TodoInventoryDatabase(t, fmt.Sprintf(todoHistorySQL, 6000)))
	h := readTodoHistory(t, d)
	var receipts, bindings int
	for _, r := range h.rows {
		if r.items != 1 {
			t.Fatal("unexpected owner group")
		}
		receipts += r.receipts
		bindings += r.bindings
	}
	if len(h.rows) != 6000 || receipts != 5625 || bindings != 750 {
		t.Fatalf("history has %d rows, %d receipts and %d bindings", len(h.rows), receipts, bindings)
	}
	overhead := len(pageKey(0)) + len(rand.Text())
	var used, fit int
	for _, page := range todoPages(h.rows, storage.ValueMost) {
		used += overhead
		for i, line := range bytes.Split(page, []byte{'\n'}) {
			if i > 0 {
				used++
			}
			used += len(line)
			if used > storage.DataMost {
				break
			}
			fit++
		}
		if used > storage.DataMost {
			break
		}
	}
	if fit <= 512 || fit >= len(h.rows) {
		t.Fatalf("no page boundary at %d", fit)
	}
	for _, tc := range []struct {
		name     string
		n, limit int
		gaps     []string
	}{
		{"flat-full", 256, 1, nil},
		{"flat-over", 257, 1, []string{"entries"}},
		{"small", 16, storage.ValueMost, nil},
		{"packed-257", 257, storage.ValueMost, nil},
		{"medium", 512, storage.ValueMost, nil},
		{"last-fit", fit, storage.ValueMost, nil},
		{"first-over", fit + 1, storage.ValueMost, []string{"data"}},
		{"heavy", len(h.rows), storage.ValueMost, []string{"data", "document"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, scope := db.StorageFixtureAt(t, d, "fixture-"+tc.name, time.Unix(100, 0))
			sample := todoHistory{rows: h.rows[:tc.n]}
			sample.importInto(t, d, scope, tc.limit, tc.gaps...)
		})
	}
}

func TestPersonalTodoStorageDenseReceipts(t *testing.T) {
	// Handoffs can outlive the five most recent display entries. Both pending
	// and recorded operations must survive even past the replay ledger limit.
	sql := fmt.Sprintf(todoHistorySQL, 1) + `
		INSERT INTO pt_handoff_receipts(todo_id,op,machine_id,session_id,kind,title,recorded_at)
		SELECT id,md5(n::text)::uuid,'box',n::text,'agent','Read',
			CASE WHEN n<257 THEN 'epoch'::timestamptz END FROM todos,generate_series(1,257) n;`
	d := todoStorageDB(t, db.TodoInventoryDatabase(t, sql))
	h := readTodoHistory(t, d)
	if len(h.rows) != 1 || h.rows[0].receipts != 257 {
		t.Fatal("incomplete handoff history")
	}
	_, scope := db.StorageFixtureAt(t, d, "fixture-handoffs", time.Unix(100, 0))
	h.importInto(t, d, scope, storage.ValueMost)
}

// The storage boundary sees opaque bytes. This fixture varies lengths and
// byte patterns independently of image decoding and upload validation.
func TestPersonalTodoStorageAttachments(t *testing.T) {
	for _, tc := range []struct {
		name        string
		count, size int
		gaps        []string
	}{
		{"handles", 32, 100, nil},
		{"extra-handle", 33, 100, []string{"blobs"}},
		{"multi-chunk", 7, 1 << 20, nil},
		{"attachment-budget", 8, 1 << 20, []string{"data"}},
		{"both-budgets", 10, 1 << 20, []string{"data", "document"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sql := fmt.Sprintf(todoHistorySQL, 1) + fmt.Sprintf(`
				INSERT INTO todo_images(todo_id,id,position,mime,width,height,data)
				SELECT id,n::text,n,'image/png',1,1,repeat(chr(64+n),%d)::bytea FROM todos,generate_series(1,%d) n;`, tc.size, tc.count)
			d := todoStorageDB(t, db.TodoInventoryDatabase(t, sql))
			h := readTodoHistory(t, d)
			if len(h.images) != tc.count {
				t.Fatal(len(h.images))
			}
			_, scope := db.StorageFixtureAt(t, d, "fixture-images", time.Unix(100, 0))
			h.importInto(t, d, scope, storage.ValueMost, tc.gaps...)
		})
	}
}

func TestPersonalTodoStorageValue(t *testing.T) {
	for _, size := range []int{65536, 65537} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			d := todoStorageDB(t, db.TodoInventoryDatabase(t, fmt.Sprintf(todoHistorySQL, 1)))
			h := readTodoHistory(t, d)
			extra := size - len(h.rows[0].line)
			if err := d.Transaction(t.Context(), func(tx pgx.Tx) error {
				_, err := tx.Exec(t.Context(), `UPDATE todos SET notes=notes||repeat('x',$1)`, extra)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			h = readTodoHistory(t, d)
			if len(h.rows[0].line) != size {
				t.Fatal(len(h.rows[0].line))
			}
			_, scope := db.StorageFixtureAt(t, d, "fixture-value", time.Unix(100, 0))
			if size == 65536 {
				h.importInto(t, d, scope, storage.ValueMost)
			} else {
				h.importInto(t, d, scope, storage.ValueMost, "value")
			}
		})
	}
}
