package settings_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/nwverse/persona/server/internal/assistant/convtags"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func observeMenu(t *testing.T, observer *pgx.Conn, revision int64, want w.LabChoice) {
	t.Helper()
	var rev int64
	var choice *bool
	var kept bool
	err := observer.QueryRow(t.Context(), `SELECT revision, (value->>'main_context_menu')::boolean, value @> $2::jsonb
		FROM settings WHERE key=$1`, settings.ProfileKey, futureProfile).Scan(&rev, &choice, &kept)
	if err != nil || rev != revision || w.LabChoiceOf(choice) != want || !kept {
		t.Fatalf("observed revision %d, menu %v, kept unknown fields %v: %v", rev, w.LabChoiceOf(choice), kept, err)
	}
}

func TestMenuCommitPostgres(t *testing.T) {
	database, observer, _ := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
	st, cache := repositorystore.New(database), new(menuCache)
	g.Put(t, st, settings.ProfileKey, json.RawMessage(futureProfile))
	ctx := t.Context()
	off := settings.SetMenu(false, nil)
	result, err := editMenu(t, ctx, cache, st, off)
	if err != nil || !result.Menu().ExplanationChanged() || result.Menu().EffectiveChanged() {
		t.Fatalf("explicit off: %+v, %v", result, err)
	}
	before := cache.Fresh(false)
	if before == nil || before.Value().MainContextMenu != w.LabOff {
		t.Fatal("missing committed profile")
	}
	observeMenu(t, observer, 2, w.LabOff)
	result, err = editMenu(t, ctx, cache, st, off)
	if err != nil || !result.NoOp() || cache.Fresh(false) != before {
		t.Fatalf("repeat: %+v, %v", result, err)
	}
	observeMenu(t, observer, 2, w.LabOff)

	// Reject the actual COMMIT, after the UPDATE has succeeded.
	_, err = observer.Exec(ctx, `CREATE FUNCTION reject_menu() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'rejected' USING ERRCODE='23514'; END $$;
		CREATE CONSTRAINT TRIGGER reject_menu AFTER UPDATE ON settings DEFERRABLE INITIALLY DEFERRED
		FOR EACH ROW EXECUTE FUNCTION reject_menu()`)
	if err != nil {
		t.Fatal(err)
	}
	result, err = editMenu(t, ctx, cache, st, settings.SetMenu(true, nil))
	_, rollback := errors.AsType[*db.SettingsRollbackError](err)
	pgErr, rejected := errors.AsType[*pgconn.PgError](err)
	_, _, pending, _ := cache.PairedRead(false)
	if !rollback || !rejected || pgErr.Code != "23514" || errors.Is(err, settings.ErrCommitUnknown) ||
		result != (settings.CommitResult{}) || pending != nil || cache.Fresh(false) != before {
		t.Fatalf("rejected commit: %+v, %v, pending=%v", result, err, pending)
	}
	observeMenu(t, observer, 2, w.LabOff)
	if _, err := observer.Exec(ctx, "DROP TRIGGER reject_menu ON settings"); err != nil {
		t.Fatal(err)
	}

	// A peer resets the choice between ReadForEdit and the comparison.
	_, result, err = settings.Update(ctx, cache, st, withDigest, func(v *menuProfile, _ settings.ProfileEdit, changes *settings.ChangeSet) error {
		if _, err := observer.Exec(ctx, "UPDATE settings SET value=$2 WHERE key=$1", settings.ProfileKey, futureProfile); err != nil {
			return err
		}
		return changes.ApplyMenu(&v.UILabs, settings.SetMenu(true, nil))
	}, nil, nil, nil, unread, t.Logf)
	p, _, pending, _ := cache.PairedRead(false)
	if !errors.Is(err, settings.ErrProfileConflict) || result != (settings.CommitResult{}) || p != before || pending != nil || cache.Fresh(false) != nil {
		t.Fatalf("conflict: %+v, %v, pending=%v", result, err, pending)
	}
	read, ok := cache.Load(ctx, func() platform.Store { return st }, withDigest, t.Logf)
	if !ok || read.Value().MainContextMenu != w.LabUnset {
		t.Fatal("did not reread the winning profile")
	}
	observeMenu(t, observer, 3, w.LabUnset)
}

// Use a single pool connection. Forward the entire query and discard only
// incoming bytes from PostgreSQL once it has answered COMMIT.
type commitWire struct {
	io.ReadWriter
	commit           []byte
	reading, dropped bool
}

func (c *commitWire) Write(p []byte) (int, error) {
	if bytes.Equal(p, c.commit) {
		c.reading = true
	}
	return c.ReadWriter.Write(p)
}

func (c *commitWire) Read(p []byte) (int, error) {
	n, err := c.ReadWriter.Read(p)
	if n > 0 && c.reading {
		c.dropped = true
		return 0, io.ErrUnexpectedEOF
	}
	return n, err
}

func TestMenuCommitLostReplyPostgres(t *testing.T) {
	database, observer, _ := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true), db.WithMaxConns(1))
	st, cache := repositorystore.New(database), new(menuCache)
	g.Put(t, st, settings.ProfileKey, json.RawMessage(futureProfile))
	ctx := t.Context()
	store := func() platform.Store { return st }
	before, ok := cache.Load(ctx, store, withDigest, t.Logf)
	if !ok {
		t.Fatal("failed to warm cache")
	}
	var wire commitWire
	if err := database.Transaction(ctx, func(tx pgx.Tx) error {
		conn := tx.Conn().PgConn()
		if err := conn.SyncConn(ctx); err != nil {
			return err
		}
		wire.ReadWriter = conn.Conn()
		*conn.Frontend() = *pgproto3.NewFrontend(&wire, &wire)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wire.commit, _ = (&pgproto3.Query{String: "commit"}).Encode(nil)
	result, err := editMenu(t, ctx, cache, st, settings.SetMenu(true, nil))
	p, _, pending, _ := cache.PairedRead(false)
	if !wire.dropped || !errors.Is(err, io.ErrUnexpectedEOF) || !errors.Is(err, settings.ErrCommitUnknown) ||
		result != (settings.CommitResult{}) || p != before || pending == nil || *pending != 1 || cache.Fresh(false) != nil {
		t.Fatalf("lost reply: dropped=%v, %+v, %v, pending=%v", wire.dropped, result, err, pending)
	}
	observeMenu(t, observer, 2, w.LabOn)
	got, ok := cache.Load(ctx, store, withDigest, t.Logf)
	if !ok || got.Value().MainContextMenu != w.LabOn || cache.Fresh(false) != got {
		t.Fatal("did not recover the committed profile")
	}
	observeMenu(t, observer, 2, w.LabOn)
}

// An adapter can lose contact before PostgreSQL finishes. Let the real
// transaction continue in the pool while the caller receives the error.
type settlingMenu struct {
	settings.RevisionStore
	observer      *pgx.Conn
	done          chan error
	writes, waits int
}

func (s *settlingMenu) CompareSettingsRevisions(ctx context.Context, expected map[string]int64, values map[string]any) (map[string]int64, bool, error) {
	if len(values) == 0 {
		s.waits++
		return s.RevisionStore.CompareSettingsRevisions(ctx, expected, nil)
	}
	s.writes++
	go func() {
		_, saved, err := s.RevisionStore.CompareSettingsRevisions(ctx, expected, values)
		if err == nil && !saved {
			err = errors.New("unexpected revision conflict")
		}
		s.done <- err
		close(s.done)
	}()
	for {
		var blocked bool
		err := s.observer.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database()
			AND lower(query)='commit' AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked)
		if err != nil {
			return nil, false, err
		}
		if blocked {
			return nil, false, io.ErrUnexpectedEOF
		}
		select {
		case <-s.done:
			return nil, false, errors.New("commit did not reach the trigger")
		default:
		}
	}
}

func TestMenuCommitSettlingPostgres(t *testing.T) {
	database, observer, _ := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
	st := &settlingMenu{RevisionStore: repositorystore.New(database), observer: observer, done: make(chan error, 1)}
	g.Put(t, st, settings.ProfileKey, json.RawMessage(futureProfile))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cache, book := new(menuCache), new(convtags.Book[menuRecord])
	view := func() (*menuRecord, error) {
		p, fresh, pending, publish := cache.PairedRead(false)
		got, _, err := book.View(ctx, st, p, fresh, pending, func(r *menuRecord, digest *int) (*menuRecord, bool) {
			*r = withDigest(*r, digest)
			return publish(r)
		})
		return got, err
	}
	before, err := view()
	if err != nil || before == nil || before.Value().MainContextMenu != w.LabUnset {
		t.Fatalf("warm paired view: %v", err)
	}
	_, err = observer.Exec(ctx, `CREATE FUNCTION hold_menu() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN PERFORM pg_advisory_xact_lock(33451); RETURN NULL; END $$;
		CREATE CONSTRAINT TRIGGER hold_menu AFTER UPDATE ON settings DEFERRABLE INITIALLY DEFERRED
		FOR EACH ROW EXECUTE FUNCTION hold_menu(); SELECT pg_advisory_lock(33451)`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = observer.Exec(context.Background(), "SELECT pg_advisory_unlock_all()")
		if st.writes > 0 {
			<-st.done
		}
	}()
	intent := settings.SetMenu(true, nil)
	if _, err := editMenu(t, ctx, cache, st, intent); !errors.Is(err, settings.ErrCommitUnknown) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("held commit: %v", err)
	}
	observeMenu(t, observer, 1, w.LabUnset)
	if _, ok := cache.Load(ctx, func() platform.Store { return st }, withDigest, t.Logf); ok {
		t.Fatal("scalar read passed an open commit")
	}
	if got, err := view(); err == nil || got != nil {
		t.Fatal("paired read served old membership during an open commit")
	}
	if _, err := editMenu(t, ctx, cache, st, intent); !errors.Is(err, unread) || st.waits != 3 || st.writes != 1 {
		t.Fatalf("edit during commit: %v, waits=%d writes=%d", err, st.waits, st.writes)
	}
	if _, err := observer.Exec(ctx, "SELECT pg_advisory_unlock(33451)"); err != nil {
		t.Fatal(err)
	}
	if err := <-st.done; err != nil {
		t.Fatal(err)
	}
	result, err := editMenu(t, ctx, cache, st, intent)
	if err != nil || !result.NoOp() || st.waits != 4 || st.writes != 1 {
		t.Fatalf("edit after commit: %+v, %v, waits=%d writes=%d", result, err, st.waits, st.writes)
	}
	got, err := view()
	if err != nil || got == nil || got.Value().MainContextMenu != w.LabOn || cache.Fresh(false) != got {
		t.Fatalf("paired view after commit: %v", err)
	}
	observeMenu(t, observer, 2, w.LabOn)
}
