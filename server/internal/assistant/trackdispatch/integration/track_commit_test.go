package integration_test

import (
	"net/http"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

// A track edit schedules a delayed direction-tree rebuild. Detach both
// callbacks before the test database closes or the test logger expires.
func trackTestService(t *testing.T, opts assistant.Options, store assistant.Store) *assistant.Service {
	t.Helper()
	var mu sync.Mutex
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		store = nil
	})
	opts.Store = func() assistant.Store {
		mu.Lock()
		defer mu.Unlock()
		return store
	}
	opts.Logf = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		if store != nil {
			t.Logf(format, args...)
		}
	}
	return assistant.New(opts)
}

func TestTrackPutCommitsAndRollsBackPostgres(t *testing.T) {
	ctx := t.Context()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip("database fixture unavailable")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	url, release, err := dbtest.Own(ctx, base)
	check(err)
	t.Cleanup(release)
	if url == base {
		t.Skip("the rollback constraint requires a disposable database")
	}
	store, err := db.Open(ctx, url, db.ManagerSet)
	check(err)
	t.Cleanup(store.Close)
	check(store.PutSetting(ctx, "assistant", assistant.Settings{MachineID: "server", Main: "main-0000-0000"}))
	for _, slug := range []string{"qa-plain", "qa-other"} {
		check(store.InsertTrack(ctx, db.Track{Slug: slug, Title: slug, Kind: "space", Template: "space"}))
	}
	check(store.NoteConversationSpaces(ctx, []db.ConversationSpace{{MachineID: "server", SessionID: "qa-lead", Space: "qa-plain"}}))
	service := trackTestService(t, assistant.Options{Hub: newDispatchSpyHub()}, store)
	service.SetExtensions(apiTrackKinds{})
	put := func(role, body string, status int, revision int64, supervisor string, archived bool) {
		t.Helper()
		w := serveReq(service, role, http.MethodPut, "/api/v1/assistant/tracks/qa-plain", body)
		if w.Code != status {
			t.Fatalf("PUT %s returned %d %s", body, w.Code, w.Body)
		}
		// Check the persisted rows separately from the manager's next GET. Tracks orders rows by slug.
		rows, err := store.Tracks(ctx)
		check(err)
		if len(rows) != 2 || rows[0].Slug != "qa-other" || rows[0].Title != "qa-other" || rows[0].Revision != 1 ||
			rows[0].ArchivedAt != nil || rows[0].Supervisor != "" {
			t.Fatalf("PUT %s changed the sibling track: %+v", body, rows)
		}
		row := rows[1]
		if row.Slug != "qa-plain" || row.Title != "Edited" || row.Revision != revision || row.Supervisor != supervisor || (row.ArchivedAt != nil) != archived {
			t.Fatalf("PUT %s left unexpected durable state: %+v", body, row)
		}
		got := findTrack(t, service, row.Slug)
		if got.Title != row.Title || got.Revision != revision || got.Archived != archived ||
			(got.Supervisor == nil) != (supervisor == "") || (got.Supervisor != nil && string(got.Supervisor.ConversationID) != supervisor) {
			t.Fatalf("GET after PUT %s disagrees with PostgreSQL: %+v", body, got)
		}
	}
	put("full", `{"revision":1,"title":"Edited"}`, http.StatusOK, 2, "", false)
	put("scoped", `{"revision":2,"title":"Denied"}`, http.StatusForbidden, 2, "", false)
	put("full", `{"revision":1,"title":"Stale"}`, http.StatusConflict, 2, "", false)
	put("full", `{"revision":2,"config_override":{"supervisor":"qa-lead"}}`, http.StatusOK, 3, "qa-lead", false)

	// Archiving ends the supervisor's seat after updating the track in the same transaction.
	// Reject just that step and check that the same revision can then be retried.
	alter := func(sql string) {
		t.Helper()
		check(store.Transaction(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, sql)
			return err
		}))
	}
	const archive = `{"revision":3,"archived":true}`
	alter(`ALTER TABLE assistant_supervisors ADD CONSTRAINT qa_keep_seat CHECK (space_slug <> 'qa-plain' OR ended_at IS NULL)`)
	put("full", archive, http.StatusServiceUnavailable, 3, "qa-lead", false)
	alter(`ALTER TABLE assistant_supervisors DROP CONSTRAINT qa_keep_seat`)
	put("full", archive, http.StatusOK, 4, "", true)
	put("full", `{"revision":4,"archived":false}`, http.StatusOK, 5, "", false)
}
