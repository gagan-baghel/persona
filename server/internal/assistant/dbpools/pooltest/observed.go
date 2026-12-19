package pooltest

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

var migratedTemplates = struct {
	sync.Mutex
	dbs map[db.Sets]string
}{dbs: map[db.Sets]string{}}

// Migrated returns a copy of a template migrated once in this test binary under dbtest.Main.
// A schema-changing test requests a fresh copy, dropped instead of recycled even if it undoes the change.
func Migrated(t testing.TB, sets db.Sets, fresh bool) string {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	migratedTemplates.Lock()
	tpl, ok := migratedTemplates.dbs[sets]
	if !ok {
		url, err := dbtest.Template(ctx, base)
		if err != nil {
			migratedTemplates.Unlock()
			t.Fatal(err)
		}
		d, err := db.Open(ctx, url, sets)
		if err != nil {
			migratedTemplates.Unlock()
			t.Fatal(err)
		}
		d.Close()
		tpl = db.DatabaseName(url)
		migratedTemplates.dbs[sets] = tpl
	}
	migratedTemplates.Unlock()
	if fresh {
		name := dbtest.Scratch(base) // under the run's name: swept with it when the run is killed (#18958)
		url, err := dbtest.Clone(ctx, base, tpl, name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if admin, err := pgx.Connect(context.Background(), base); err == nil {
				_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
				_ = admin.Close(context.Background())
			}
		})
		return url
	}
	url, err := dbtest.Copy(ctx, base, tpl)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := dbtest.Return(dbtest.ForTest(ctx, t.Name()), base, url); err != nil {
			t.Logf("dbtest: database not reused: %v", err)
		}
	})
	return url
}

// OpenObserved opens the migrated copy, strict about reentrancy, and an independent observer session.
func OpenObserved(t *testing.T, url string, opts ...db.OpenOption) (*db.DB, *pgx.Conn, string) {
	t.Helper()
	ctx := t.Context()
	allOpts := append([]db.OpenOption{db.WithStrictReentrant(), db.WithLogf(t.Logf)}, opts...)
	database, err := db.Open(ctx, url, db.ManagerSet, allOpts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	obs, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = obs.Close(context.Background()) })
	return database, obs, url
}
