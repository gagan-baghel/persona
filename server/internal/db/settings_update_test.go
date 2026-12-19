package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestUpdateSettingSerializesIndependentPools(t *testing.T) {
	db := open(t)
	other := connectTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	const key = "connector-preferences-test"
	patch := func(field string, value bool) func(json.RawMessage) (json.RawMessage, error) {
		return func(raw json.RawMessage) (json.RawMessage, error) {
			current := map[string]bool{}
			if raw != nil {
				if err := json.Unmarshal(raw, &current); err != nil {
					return nil, err
				}
			}
			current[field] = value
			return json.Marshal(current)
		}
	}

	firstEntered, releaseFirst := make(chan struct{}), make(chan struct{})
	first, second := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := db.UpdateSetting(ctx, key, func(raw json.RawMessage) (json.RawMessage, error) {
			close(firstEntered)
			select {
			case <-releaseFirst:
				return patch("archive", false)(raw)
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
		first <- err
	}()
	select {
	case <-firstEntered:
	case err := <-first:
		t.Fatalf("first update did not enter the edit: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	go func() {
		raw, err := other.UpdateSetting(ctx, key, patch("inbox", true))
		if err == nil {
			var committed map[string]bool
			if err = json.Unmarshal(raw, &committed); err == nil {
				if archive, ok := committed["archive"]; !ok || archive || !committed["inbox"] {
					err = errors.New("second update did not return both committed fields")
				}
			}
		}
		second <- err
	}()
	check := time.NewTicker(5 * time.Millisecond)
	defer check.Stop()
	for {
		var blocked bool
		err := db.pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity WHERE datname = current_database()
				AND cardinality(pg_blocking_pids(pid)) > 0
		)`).Scan(&blocked)
		if err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case err := <-second:
			t.Fatalf("a second writer finished before the first released its transaction: %v", err)
		case <-check.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	close(releaseFirst)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}

	refused := errors.New("edit refused")
	if raw, err := db.UpdateSetting(ctx, key, func(json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{}`), refused
	}); raw != nil || !errors.Is(err, refused) {
		t.Fatalf("refused edit returned %s, %v", raw, err)
	}
	var saved map[string]bool
	if ok, err := other.Setting(ctx, key, &saved); err != nil || !ok || len(saved) != 2 || saved["archive"] || !saved["inbox"] {
		t.Fatalf("saved settings = %v, %v, %v", saved, ok, err)
	}
}

type settingsTestRow struct {
	value    string
	revision int64
	updated  time.Time
}

// A missing row has the zero value; value::text distinguishes it from any JSONB value (including JSON null).
func readSettingsTestRow(t *testing.T, d *DB, key string) settingsTestRow {
	t.Helper()
	var r settingsTestRow
	err := d.pool.QueryRow(t.Context(), `SELECT value::text, revision, updated_at FROM settings WHERE key=$1`, key).Scan(&r.value, &r.revision, &r.updated)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
	return r
}

func TestCompareSettingsReadOnlyCompanions(t *testing.T) {
	d, ctx := open(t), t.Context()
	const key, missing, write = "z.companion", "z.missing", "a.write"
	if err := d.PutSetting(ctx, key, map[string]int{"original": 1}); err != nil {
		t.Fatal(err)
	}
	before := readSettingsTestRow(t, d, key)
	revs, ok, err := d.CompareSettingsRevisions(ctx, map[string]int64{key: before.revision, missing: 0, write: -1}, map[string]any{write: nil})
	if err != nil || !ok || !maps.Equal(revs, map[string]int64{key: before.revision, missing: 0, write: 1}) {
		t.Fatalf("matching companions: %v %t %v", revs, ok, err)
	}
	if got := readSettingsTestRow(t, d, key); got != before {
		t.Fatalf("read-only row changed: before=%v after=%v", before, got)
	}
	if got := readSettingsTestRow(t, d, missing); got != (settingsTestRow{}) {
		t.Fatalf("materialized missing companion: %v", got)
	}
	written := readSettingsTestRow(t, d, write)
	if written.value != "null" {
		t.Fatalf("nil setting was not written as JSON null: %v", written)
	}
	for _, expected := range []map[string]int64{{key: before.revision + 1}, {key: 0}, {missing: 1}} {
		revs, ok, err := d.CompareSettingsRevisions(ctx, expected, map[string]any{write: "stale"})
		if err != nil || ok || revs != nil {
			t.Fatalf("stale companion: %v %t %v", revs, ok, err)
		}
		if got := readSettingsTestRow(t, d, write); got != written {
			t.Fatalf("conflict leaked earlier sorted write: %v", got)
		}
	}
}

func TestCompareSettingsWithAttentionDigestAtomic(t *testing.T) {
	d, ctx := open(t), t.Context()
	const profile, guard = "assistant", "z.guard"
	checkSnapshot := func(wantRevision int64, wantValue string, wantDigest int) {
		t.Helper()
		value := "unchanged output"
		rev, digest, err := d.SettingsWithAttentionDigestRevision(ctx, profile, &value)
		if err != nil || rev != wantRevision || value != wantValue || digest == nil || *digest != wantDigest {
			t.Fatalf("snapshot: rev=%d value=%q digest=%v want=(%d,%q,%d), err=%v", rev, value, digest, wantRevision, wantValue, wantDigest, err)
		}
	}
	if err := d.PutAttentionDigest(ctx, 30); err != nil {
		t.Fatal(err)
	}
	checkSnapshot(0, "unchanged output", 30) // a missing profile must not hide the standalone digest
	create := map[string]int64{profile: 0, guard: 0}
	if ok, err := d.CompareSettingsWithAttentionDigest(ctx, create, map[string]any{profile: "saved"}, 60); err != nil || !ok {
		t.Fatalf("create profile + digest: %t %v", ok, err)
	}
	checkSnapshot(1, "saved", 60)
	if err := d.PutSetting(ctx, guard, true); err != nil {
		t.Fatal(err)
	}
	before := readSettingsTestRow(t, d, profile)
	values := map[string]any{profile: "failed", "assistant.tags": []string{"failed"}}
	if ok, err := d.CompareSettingsWithAttentionDigest(ctx, map[string]int64{profile: 1, guard: 0}, values, 120); err != nil || ok {
		t.Fatalf("stale companion: %t %v", ok, err)
	}
	checkSnapshot(1, "saved", 60)
	if ok, err := d.CompareSettingsWithAttentionDigest(ctx, map[string]int64{profile: 1}, values, -1); err == nil || ok {
		t.Fatalf("invalid digest: %t %v", ok, err)
	}
	checkSnapshot(1, "saved", 60)
	if got := readSettingsTestRow(t, d, profile); got != before {
		t.Fatalf("failed edit changed profile: %v", got)
	}
	if got := readSettingsTestRow(t, d, "assistant.tags"); got.revision != 0 {
		t.Fatalf("failed edit left companion setting: %v", got)
	}
}

// Observe PostgreSQL's wait graph, rather than assuming a goroutine reached a lock based on elapsed time.
func waitForSettingsWriter(t *testing.T, ctx context.Context, q settingRowQuerier, holder uint32, done <-chan error) {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		var blocked bool
		if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND $1::int=ANY(pg_blocking_pids(pid)))`, int32(holder)).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("writer finished before lock release: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-tick.C:
		}
	}
}

func TestCompareSettingsCompanionLocksToCommit(t *testing.T) {
	d, other := open(t), connectTestDB(t)
	for _, tc := range []struct {
		name    string
		present bool
		op      string
	}{
		{"missing raw insert", false, "insert"}, {"missing ordinary put", false, "put"}, {"existing raw update", true, "update"}, {"first conversation deletion", false, "delete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			key, want := tc.name, int64(0)
			if tc.op == "delete" {
				key = ConversationDeletionsKey
			}
			if tc.present {
				if err := d.PutSetting(ctx, key, "before"); err != nil {
					t.Fatal(err)
				}
				want = 1
			}
			// Keep the real CAS transaction open after it has performed every check and write.
			held, release, checked := make(chan uint32, 1), make(chan struct{}), make(chan error, 1)
			go func() {
				_, ok, err := d.compareSettingsRevisions(ctx, map[string]int64{key: want}, map[string]any{"move." + tc.name: true}, func(tx pgx.Tx) error {
					held <- tx.Conn().PgConn().PID()
					select {
					case <-release:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				})
				if !ok && err == nil {
					err = errors.New("matching companion refused")
				}
				checked <- err
			}()
			var pid uint32
			select {
			case pid = <-held:
			case err := <-checked:
				t.Fatalf("CAS never reached callback: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if tc.present {
				// An existing companion must not put the whole table behind this transaction.
				if err := other.PutSetting(ctx, "unrelated", 1); err != nil {
					t.Fatal(err)
				}
			}
			writer := make(chan error, 1)
			go func() {
				var err error
				switch tc.op {
				case "insert":
					_, err = other.pool.Exec(ctx, `INSERT INTO settings(key,value) VALUES ($1,'true')`, key)
				case "put":
					err = other.PutSetting(ctx, key, true)
				case "update":
					_, err = other.pool.Exec(ctx, `UPDATE settings SET value='true' WHERE key=$1`, key)
				case "delete":
					_, err = other.PutConversationDeletionPages(ctx, "machine", "session", json.RawMessage(`{"session_id":"session"}`))
				}
				writer <- err
			}()
			waitForSettingsWriter(t, ctx, d.pool, pid, writer)
			close(release)
			if err := <-checked; err != nil {
				t.Fatal(err)
			}
			if err := <-writer; err != nil {
				t.Fatal(err)
			}
			if got := readSettingsTestRow(t, d, key); got.revision <= want {
				t.Fatalf("writer did not commit: %v", got)
			}
			revs, ok, err := d.CompareSettingsRevisions(ctx, map[string]int64{key: want}, map[string]any{"move.stale": true})
			if err != nil || ok || revs != nil || readSettingsTestRow(t, d, "move.stale").revision != 0 {
				t.Fatalf("stale move after writer commit: %v %t %v", revs, ok, err)
			}
		})
	}
}

func TestCompareSettingsAbsenceWaitsForOlderWriter(t *testing.T) {
	d, other := open(t), connectTestDB(t)
	lease, err := d.AcquireManagerWriterLease(t.Context(), "test-manager", time.Minute)
	if err != nil || lease == nil {
		t.Fatalf("acquire test lease: %v", err)
	}
	d.SetWriterLease(lease)
	for _, op := range []string{"insert commits", "insert rolls back", "older row locker inserts"} {
		t.Run(op, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			tx, err := other.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(context.Background())
			insert := func() error {
				_, err := tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES ($1,'true')`, op)
				return err
			}
			if op == "older row locker inserts" {
				// A legacy lease-checked writer holds only ROW SHARE before it issues DML. The absence fence
				// must wait without first taking the lease row or a settings row it could need next.
				if _, err = tx.Exec(ctx, `SELECT 1 FROM settings WHERE key=$1 FOR SHARE`, ManagerWriterLeaseKey); err != nil {
					t.Fatal(err)
				}
			} else if err = insert(); err != nil {
				t.Fatal(err)
			}
			rolledBack := op == "insert rolls back"
			result := make(chan error, 1)
			go func() {
				revs, ok, err := d.CompareSettingsRevisions(ctx, map[string]int64{op: 0}, map[string]any{"checked." + op: true})
				if err == nil && (ok != rolledBack || (!ok && revs != nil)) {
					err = fmt.Errorf("saved=%t revs=%v, want saved=%t", ok, revs, rolledBack)
				}
				result <- err
			}()
			waitForSettingsWriter(t, ctx, tx, tx.Conn().PgConn().PID(), result)
			if op == "older row locker inserts" {
				if err := insert(); err != nil {
					t.Fatal(err)
				}
			}
			if rolledBack {
				err = tx.Rollback(ctx)
			} else {
				err = tx.Commit(ctx)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := <-result; err != nil {
				t.Fatal(err)
			}
			if got := readSettingsTestRow(t, d, "checked."+op); (got.revision != 0) != rolledBack {
				t.Fatalf("unexpected dependent write: %v", got)
			}
		})
	}
}
