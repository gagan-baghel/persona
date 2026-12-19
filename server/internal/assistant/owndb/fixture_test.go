package owndb

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/managerconf"
)

// The parts of the root's database kit (its owndb_test.go) the moved tests use. The root keeps the kit for its
// other tests.

// newDatabase is a database of its own next to the test's, dropped at the end.
func newDatabase(t *testing.T) string {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	name := dbtest.Scratch(base) // under the run's name: swept with it when the run is killed (#18958)
	url, err := db.WithDatabase(base, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureDatabase(context.Background(), url); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dropDatabase(base, name) })
	return url
}

var migratedTemplates = struct {
	sync.Mutex
	dbs map[db.Sets]string
}{dbs: map[db.Sets]string{}}

// newMigratedDatabase is a database of its own next to the test's with sets' migrations applied: a new copy of a
// template migrated once per test binary, dropped when the test ends. Every test here changes a database's structure on
// purpose (the move to a database of the manager's own, the drop of the shared tables), so none is handed on to the
// next test, as the root's kit does after freshDatabases.
func newMigratedDatabase(t testing.TB, sets db.Sets) string {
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
	name := dbtest.Scratch(base) // under the run's name: swept with it when the run is killed (#18958)
	url, err := dbtest.Clone(ctx, base, tpl, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dropDatabase(base, name) })
	return url
}

// dropDatabase drops the test's database name next to base, whoever is still connected to it.
func dropDatabase(base, name string) {
	if admin, err := pgx.Connect(context.Background(), base); err == nil {
		_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
		_ = admin.Close(context.Background())
	}
}

func execIn(t *testing.T, url, q string) {
	t.Helper()
	c, err := pgx.Connect(context.Background(), url+"&application_name=persona-test")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	if _, err := c.Exec(context.Background(), q); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func countIn(t *testing.T, url, q string) int {
	t.Helper()
	c, err := pgx.Connect(context.Background(), url+"&application_name=persona-test")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	var n int
	if err := c.QueryRow(context.Background(), q).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// providing is a Provisioner that always gives the database at url, as a container (made: created).
func providing(url string, created *bool) Provisioner {
	return func(context.Context, string, string, managerconf.OwnDatabase) (managerconf.OwnDatabase, bool, error) {
		c := false
		if created != nil {
			c = *created
		}
		return managerconf.OwnDatabase{URL: url, Container: "persona-mgr-x-pg"}, c, nil
	}
}
