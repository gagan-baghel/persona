package grouptest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/convtags"
	"github.com/nwverse/persona/server/internal/assistant/settings"
)

// ObservedPair requires both rows to exist in the same committed snapshot.
func ObservedPair(t *testing.T, c *pgx.Conn) [2]Row {
	t.Helper()
	rows := ObservedOptionalPair(t, c)
	if rows[0].Rev == 0 || rows[1].Rev == 0 {
		t.Fatal("expected both profile and membership rows")
	}
	return rows
}

// ObservedOptionalPair reads both values and revisions in one statement on an independent session.
// A missing row is the zero Row, distinct from a stored JSON null.
func ObservedOptionalPair(t *testing.T, c *pgx.Conn) [2]Row {
	t.Helper()
	var rows [2]Row
	if err := c.QueryRow(t.Context(), `SELECT coalesce(p.value::text,''), coalesce(p.revision,0), coalesce(b.value::text,''), coalesce(b.revision,0)
		FROM (VALUES (1)) AS seed(n) LEFT JOIN settings p ON p.key=$1 LEFT JOIN settings b ON b.key=$2`, settings.ProfileKey, convtags.BookKey).Scan(&rows[0].JSON, &rows[0].Rev, &rows[1].JSON, &rows[1].Rev); err != nil {
		t.Fatal(err)
	}
	return rows
}

// RejectTrip rejects the second SQL write of the move; dropping the constraint permits the exact same request.
func RejectTrip(t *testing.T, c *pgx.Conn) func() {
	t.Helper()
	if _, err := c.Exec(t.Context(), `ALTER TABLE settings ADD CONSTRAINT reject_trip_tag CHECK (key <> 'assistant.conversation_tags' OR NOT ((value #> '{conv-b-0002,tags}') ? 'trip'))`); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := c.Exec(t.Context(), `ALTER TABLE settings DROP CONSTRAINT reject_trip_tag`); err != nil {
			t.Fatal(err)
		}
	}
}

// BlockedMove runs through the unmodified database store, not a decorated CAS. It commits the
// sibling tag write only when PostgreSQL identifies that transaction as the handler's blocker.
func BlockedMove(t *testing.T, h http.Handler, observer *pgx.Conn, url string) (winner [2]Row, answer *httptest.ResponseRecorder) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	winner = ObservedPair(t, observer)
	writer, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close(context.Background())
	tx, err := writer.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if err := tx.QueryRow(ctx, `UPDATE settings SET value=jsonb_set(value,'{conv-a-0001,tags}',(value #> '{conv-a-0001,tags}') || '["elsewhere"]'::jsonb) WHERE key=$1 RETURNING value::text,revision`, convtags.BookKey).Scan(&winner[1].JSON, &winner[1].Rev); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	p := new(Trace)
	go func() { defer close(done); answer = HTTP(p.Context(ctx), h, "full", http.MethodPut, Move, Trip) }()
	defer func() { cancel(); <-done }()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		var blocked bool
		if err := observer.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid)))`, int32(writer.PgConn().PID())).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case <-done:
			t.Fatalf("move finished before writer committed: %d %s", answer.Code, answer.Body)
		case <-ctx.Done():
			t.Fatal("move did not block on the writer")
		case <-tick.C:
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("move did not finish after the competing commit")
	}
	p.WantEvents(t, 0)
	return winner, answer
}
