package dbtest

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// A run's cleanup takes extra connections only out of the drop slots every run shares (#19462): with all but one slot
// held elsewhere, it drops on at most two connections. Its order is the tests' own databases and the templates, then the
// run's own, then the assistant's second.
func TestCleanupKeepsToTheDropSlots(t *testing.T) {
	base := os.Getenv(Env)
	if base == "" {
		t.Skip(Env + " not set")
	}
	ctx := context.Background()
	holder, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	// Another run's cleanup releases its slots within its deadline.
	wait, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for i := range dropSlots - 1 {
		if _, err := holder.Exec(wait, `SELECT pg_advisory_lock(`+dropSlotKey+`, $1)`, i); err != nil {
			t.Fatalf("slot %d: %v", i, err)
		}
	}
	runURL, done, err := Own(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := databaseOf(runURL)
	tpl, err := Template(ctx, runURL)
	if err != nil {
		t.Fatal(err)
	}
	order := []string{databaseOf(tpl)}
	for range 2 {
		u, err := Clone(ctx, runURL, "", Scratch(runURL))
		if err != nil {
			t.Fatal(err)
		}
		order = append(order, databaseOf(u))
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	if _, err := admin.Exec(ctx, `CREATE DATABASE "`+name+`_manager"`); err != nil {
		t.Fatal(err)
	}
	order = append(order, name, name+"_manager")
	t.Cleanup(func() { // what the cleanup left
		for _, n := range order {
			drop(context.Background(), admin, n)
		}
	})
	if got := runDatabases(ctx, admin, name); !slices.Equal(got[3:], order[3:]) || len(got) != len(order) {
		t.Fatalf("cleanup order %v, want the tests' own and the template, then %v", got, order[3:])
	}
	done()
	dropWorkers.Lock()
	n := dropWorkers.n
	dropWorkers.Unlock()
	if n < 1 || n > 2 {
		t.Fatalf("dropped on %d connections with one slot free", n)
	}
	var left int
	for _, d := range order {
		var there bool
		if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, d).Scan(&there); err != nil {
			t.Fatal(err)
		}
		if there {
			left++
		}
	}
	// Under a deploy's load five drops on two connections outlast the deadline; TestOwnDatabases, with the slots free,
	// is the one that wants every database gone.
	t.Logf("%d connections; %d of %d databases left", n, left, len(order))
}

// At its deadline a cleanup stops waiting for a drop but does not cancel it (#20956): the drop goes on and finishes on
// the server once what held it up is gone. Here that is a lock; under a deploy's load it is a checkpoint.
func TestCleanupLeavesTheDropsUnderWayToTheServer(t *testing.T) {
	base := os.Getenv(Env)
	if base == "" {
		t.Skip(Env + " not set")
	}
	ctx := context.Background()
	runURL, done, err := Own(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(done)
	u, err := Clone(ctx, runURL, "", Scratch(runURL))
	if err != nil {
		t.Fatal(err)
	}
	name := databaseOf(u)
	ident := pgx.Identifier{name}.Sanitize()
	holder, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	tx, err := holder.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// A comment locks its database until the transaction ends, and DROP DATABASE waits for that lock.
	if _, err := tx.Exec(ctx, `COMMENT ON DATABASE `+ident+` IS 'held'`); err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	returned := make(chan struct{})
	go func() {
		dropAll(deadline, base, admin, []string{name})
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(time.Minute):
		t.Fatal("the cleanup waited past its deadline for a drop that cannot finish yet")
	}
	var waiting bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
		WHERE state = 'active' AND starts_with(query, 'DROP DATABASE') AND strpos(query, $1) > 0)`, name).Scan(&waiting); err != nil {
		t.Fatal(err)
	}
	if !waiting {
		t.Fatal("the drop was cancelled at the cleanup's deadline")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	// The waiting drop takes the lock first and keeps it until it commits: waiting for the lock is waiting for the drop.
	wait, cancelWait := context.WithTimeout(ctx, time.Minute)
	defer cancelWait()
	_, err = holder.Exec(wait, `COMMENT ON DATABASE `+ident+` IS NULL`)
	if pe := (*pgconn.PgError)(nil); !errors.As(err, &pe) || pe.Code != "3D000" { // invalid_catalog_name
		t.Fatalf("after the lock: %v, want %s gone", err, name)
	}
}
