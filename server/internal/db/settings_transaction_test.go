package db

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Drop bytes received from the real server during COMMIT, not the outgoing request. A separate
// connection checks what actually committed. No transaction hook simulates database success.
type dropCommitReply struct{ reading atomic.Bool }

func (d *dropCommitReply) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.EqualFold(q.SQL, "commit") {
		d.reading.Store(true)
	}
	return ctx
}
func (*dropCommitReply) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

type commitReader struct {
	io.Reader
	drop *dropCommitReply
}

func (r commitReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 && r.drop.reading.Swap(false) {
		return 0, io.ErrUnexpectedEOF
	}
	return n, err
}

func TestSettingsRevisionCommitOutcome(t *testing.T) {
	url := migratedDatabase(t, ManagerSet)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	observer, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close(context.Background())
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	lost := new(dropCommitReply)
	cfg.ConnConfig.Tracer = lost
	cfg.ConnConfig.BuildFrontend = func(r io.Reader, w io.Writer) *pgproto3.Frontend {
		return pgproto3.NewFrontend(commitReader{r, lost}, w)
	}
	p, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	d := &DB{pool: wrapPool(p), sets: ManagerSet}
	const key = "test.settings_commit_outcome"
	expected, values := map[string]int64{key: 0}, map[string]any{key: true}
	count := func(want int) {
		t.Helper()
		var n int
		if err := observer.QueryRow(ctx, `SELECT count(*) FROM settings WHERE key=$1`, key).Scan(&n); err != nil || n != want {
			t.Fatalf("observed %d rows, want %d: %v", n, want, err)
		}
	}
	// Exactly the same transport error before COMMIT is a definite rollback.
	_, saved, err := d.compareSettingsRevisions(ctx, expected, values, func(pgx.Tx) error { return io.ErrUnexpectedEOF })
	if _, rolledBack := errors.AsType[*SettingsRollbackError](err); saved || !rolledBack || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("pre-commit failure: saved=%t error=%v", saved, err)
	}
	count(0)
	// Only the COMMIT reply disappears, after the writes reached the server.
	_, saved, err = d.CompareSettingsRevisions(ctx, expected, values)
	if _, rolledBack := errors.AsType[*SettingsRollbackError](err); saved || rolledBack || !errors.Is(err, io.ErrUnexpectedEOF) || lost.reading.Load() {
		t.Fatalf("lost commit reply: saved=%t error=%v", saved, err)
	}
	count(1)
	// A deferred constraint violation is also a COMMIT error, but PostgreSQL confirms rollback.
	plain, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	d = &DB{pool: wrapPool(plain), sets: ManagerSet}
	expected[key], values[key] = 1, false
	_, saved, err = d.compareSettingsRevisions(ctx, expected, values, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TEMP TABLE deferred_probe (id int UNIQUE DEFERRABLE INITIALLY DEFERRED); INSERT INTO deferred_probe VALUES (1), (1)`)
		return err
	})
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if _, rolledBack := errors.AsType[*SettingsRollbackError](err); saved || !rolledBack || !ok || pgErr.Code != "23505" {
		t.Fatalf("rejected commit: saved=%t error=%v", saved, err)
	}
	var rev int64
	var value bool
	if err := observer.QueryRow(ctx, `SELECT revision, value::boolean FROM settings WHERE key=$1`, key).Scan(&rev, &value); err != nil || rev != 1 || !value {
		t.Fatalf("rejected commit changed row: rev=%d value=%t err=%v", rev, value, err)
	}
}
