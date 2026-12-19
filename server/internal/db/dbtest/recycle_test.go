package dbtest

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// recycleRun is a run's database with a template migrated as a test package's would be, and a recycler of the test's own
// that checks returned databases after Return returns, as in a run under Main.
type recycleRun struct {
	own      string
	template string
	admin    *pgx.Conn
	ctx      context.Context
}

// templateSchema stands for the migrations: a table the template has rows in (the migration records), tables with a
// serial and an identity column and a foreign key, a sequence of its own, an enum, a view and a function.
const templateSchema = `
	CREATE TABLE kept (v text PRIMARY KEY);
	INSERT INTO kept VALUES ('one'), ('two');
	CREATE TABLE parent (id serial PRIMARY KEY, v text);
	CREATE TABLE child (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, parent int REFERENCES parent);
	CREATE SEQUENCE loose;
	CREATE TYPE mood AS ENUM ('calm');
	CREATE VIEW parents AS SELECT * FROM parent;
	CREATE FUNCTION twice(int) RETURNS int LANGUAGE sql AS 'SELECT $1 * 2';`

func newRecycleRun(t *testing.T) *recycleRun {
	t.Helper()
	base := os.Getenv(Env)
	if base == "" {
		t.Skip(Env + " not set")
	}
	saved := bin
	bin = newRecycler()
	bin.late = true
	t.Cleanup(func() { bin = saved })
	ctx := context.Background()
	own, done, err := Own(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(done)
	t.Cleanup(bin.settle) // before done, as in Main: cleanups run last first
	tpl, err := Template(ctx, own)
	if err != nil {
		t.Fatal(err)
	}
	c, err := pgx.Connect(ctx, tpl)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(ctx, templateSchema); err != nil {
		t.Fatal(err)
	}
	_ = c.Close(ctx)
	admin, err := pgx.Connect(ctx, own)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	return &recycleRun{own: own, template: databaseOf(tpl), admin: admin, ctx: ctx}
}

// copy takes a database from Copy and says which one it is.
func (r *recycleRun) copy(t *testing.T) (string, uint32) {
	t.Helper()
	u, err := Copy(r.ctx, r.own, r.template)
	if err != nil {
		t.Fatal(err)
	}
	if !IsScratch(u) {
		t.Fatalf("%s is not named as a test's own database", u)
	}
	return u, r.oid(t, databaseOf(u))
}

// give hands u back with Return and waits for the rest of the return: it says why the database was dropped, as Return
// itself does outside Main.
func (r *recycleRun) give(t *testing.T, u string) error {
	t.Helper()
	_, before, _ := bin.counts()
	if err := Return(r.ctx, r.own, u); err != nil {
		return err
	}
	return refusedSince(before)
}

// refusedSince waits for the returns under way and says why the last database refused was, when there were more than
// before refused; else nil.
func refusedSince(before int) error {
	bin.settle()
	if _, refused, why := bin.counts(); refused > before {
		return errors.New(why[len(why)-1])
	}
	return nil
}

func (r *recycleRun) oid(t *testing.T, name string) uint32 {
	t.Helper()
	var oid uint32
	if err := r.admin.QueryRow(r.ctx, `SELECT coalesce(max(oid), 0) FROM pg_database WHERE datname = $1`, name).Scan(&oid); err != nil {
		t.Fatal(err)
	}
	return oid
}

func (r *recycleRun) exists(t *testing.T, oid uint32) bool {
	t.Helper()
	var n int
	if err := r.admin.QueryRow(r.ctx, `SELECT count(*) FROM pg_database WHERE oid = $1`, oid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

// scratches counts the test databases next to the run's.
func (r *recycleRun) scratches(t *testing.T) int {
	t.Helper()
	var n int
	if err := r.admin.QueryRow(r.ctx, `SELECT count(*) FROM pg_database WHERE starts_with(datname, $1)`,
		databaseOf(r.own)+"_t_").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (r *recycleRun) exec(t *testing.T, u string, sql string) {
	t.Helper()
	c, err := pgx.Connect(r.ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(r.ctx)
	if _, err := c.Exec(r.ctx, sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (r *recycleRun) value(t *testing.T, u string, sql string) string {
	t.Helper()
	c, err := pgx.Connect(r.ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(r.ctx)
	var v string
	if err := c.QueryRow(r.ctx, sql).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// A database a test filled and left with a session open comes back to the next test as a fresh copy of the template
// would be: empty but for the template's rows, every sequence where it started, under a new name; the session that was
// left open is closed, and the old name reaches nothing, once Return has returned. The next Copy once the check is done
// gets that database.
func TestAReturnedDatabaseComesBackAsAFreshCopy(t *testing.T) {
	r := newRecycleRun(t)
	a, oid := r.copy(t)
	r.exec(t, a, `INSERT INTO parent (v) SELECT 'p' || i FROM generate_series(1, 50) i;
		INSERT INTO child (parent) SELECT id FROM parent;
		SELECT nextval('loose') FROM generate_series(1, 7);
		CREATE TEMP TABLE scratch (x int); INSERT INTO scratch VALUES (1);
		INSERT INTO parent (v) VALUES ('emptied by hand'); DELETE FROM parent WHERE v = 'emptied by hand'`)
	leaked, err := pgx.Connect(r.ctx, a) // a pool the test never closed
	if err != nil {
		t.Fatal(err)
	}
	defer leaked.Close(context.Background())
	if _, err := leaked.Exec(r.ctx, `CREATE TEMP TABLE mine (x int)`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := Return(r.ctx, r.own, a); err != nil {
		t.Fatalf("refused: %v", err)
	}
	t.Logf("returned in %v", time.Since(start))
	if _, err := leaked.Exec(r.ctx, `SELECT 1`); err == nil {
		t.Fatal("the session left open still works")
	}
	if c, err := pgx.Connect(r.ctx, a); err == nil {
		_ = c.Close(r.ctx)
		t.Fatal("the old name still reaches the database")
	}
	bin.settle()
	b, again := r.copy(t)
	if again != oid || b == a {
		t.Fatalf("not recycled: %s (%d), was %s (%d)", b, again, a, oid)
	}
	for _, c := range []struct{ sql, want string }{
		{`SELECT count(*)::text FROM parent`, "0"},
		{`SELECT count(*)::text FROM child`, "0"},
		{`SELECT string_agg(v, ',' ORDER BY v) FROM kept`, "one,two"},
		{`SELECT nextval('loose')::text`, "1"},
		{`INSERT INTO parent (v) VALUES ('x') RETURNING id::text`, "1"},
		{`INSERT INTO child (parent) VALUES (1) RETURNING id::text`, "1"},
		{`SELECT count(*)::text FROM pg_class WHERE relpersistence = 't'`, "0"},
		{`SELECT current_setting('synchronous_commit')`, "off"},
	} {
		if got := r.value(t, b, c.sql); got != c.want {
			t.Errorf("%s: %s, want %s", c.sql, got, c.want)
		}
	}
	if err := r.give(t, b); err != nil {
		t.Fatalf("refused the second time: %v", err)
	}
	if recycled, refused, _ := bin.counts(); recycled != 1 || refused != 0 {
		t.Fatalf("recycled %d, refused %d", recycled, refused)
	}
}

// inDatabase runs sql (with %I for the database's name) on the database the session is connected to.
func inDatabase(sql string) string {
	return `DO $$ BEGIN EXECUTE format('` + strings.ReplaceAll(sql, "'", "''") + `', current_database()); END $$`
}

// A database whose structure, settings or template rows a test changed is not what a fresh copy is: the check Return
// makes says how it differs. Each change is made in a transaction the check reads in and that is rolled back after, so
// that checking these drops no database (each drop is a checkpoint of the whole server, #19462); the database comes
// back unchanged and is handed on at the end. A change undone in full leaves the catalogs as they were and passes: what
// the check compares is what is there, not what happened, which is why a test that changes the structure on purpose
// asks for a new database.
func TestAChangedDatabaseIsNotAFreshCopy(t *testing.T) {
	r := newRecycleRun(t)
	u, oid := r.copy(t)
	bin.mu.Lock()
	want := bin.shapes[r.template]
	bin.mu.Unlock()
	if want == nil {
		t.Fatal("no fresh copy's shape was read")
	}
	conn, err := pgx.Connect(r.ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, sql, says string }{
		{"a table", `CREATE TABLE extra (x int)`, "catalog"},
		{"a column", `ALTER TABLE parent ADD COLUMN w int`, "catalog"},
		{"a dropped column", `ALTER TABLE parent DROP COLUMN v CASCADE`, "catalog"},
		{"a table renamed", `ALTER TABLE child RENAME TO children`, "catalog"},
		{"an index", `CREATE INDEX ON parent (v)`, "catalog"},
		{"a constraint", `ALTER TABLE parent ADD CONSTRAINT short CHECK (length(v) < 5)`, "catalog"},
		{"a constraint added and dropped", `ALTER TABLE parent ADD CONSTRAINT short CHECK (length(v) < 5);
			ALTER TABLE parent DROP CONSTRAINT short`, ""},
		{"a trigger added and dropped", `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN NULL; END';
			CREATE TRIGGER refuse BEFORE INSERT ON parent FOR EACH ROW EXECUTE FUNCTION refuse();
			DROP TRIGGER refuse ON parent; DROP FUNCTION refuse()`, ""},
		{"a function", `CREATE OR REPLACE FUNCTION twice(int) RETURNS int LANGUAGE sql AS 'SELECT $1 * 3'`, "catalog"},
		{"a view", `CREATE OR REPLACE VIEW parents AS SELECT * FROM parent WHERE id > 0`, "catalog"},
		{"an enum value", `ALTER TYPE mood ADD VALUE 'glad'`, "catalog"},
		{"a type", `CREATE TYPE pair AS (a int, b int)`, "catalog"},
		{"a sequence", `ALTER SEQUENCE loose INCREMENT 2`, "catalog"},
		{"row security", `ALTER TABLE parent ENABLE ROW LEVEL SECURITY`, "catalog"},
		{"a policy", `CREATE POLICY mine ON parent USING (true)`, "catalog"},
		{"a privilege", `GRANT SELECT ON parent TO PUBLIC`, "catalog"},
		{"a comment", `COMMENT ON TABLE parent IS 'changed'`, "catalog"},
		{"a schema", `CREATE SCHEMA other`, "catalog"},
		{"an extension", `CREATE EXTENSION IF NOT EXISTS pgcrypto`, "catalog"},
		{"a large object", `SELECT lo_create(0)`, "catalog"},
		{"a database setting", inDatabase(`ALTER DATABASE %I SET work_mem = '8MB'`), "database"},
		{"a connection limit", inDatabase(`ALTER DATABASE %I CONNECTION LIMIT 50`), "database"},
		{"a template row changed", `UPDATE kept SET v = 'three' WHERE v = 'two'`, "table public.kept"},
		{"a template row removed", `DELETE FROM kept WHERE v = 'one'`, "table public.kept"},
		{"a template row added", `INSERT INTO kept VALUES ('three')`, "table public.kept"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tx, err := conn.Begin(r.ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(r.ctx) }()
			if _, err := tx.Exec(r.ctx, c.sql); err != nil {
				var pe *pgconn.PgError
				if c.name == "an extension" && errors.As(err, &pe) && (pe.Code == "58P01" || pe.Code == "0A000" || pe.Code == "42501") {
					t.Skipf("no extension to create: %v", err)
				}
				t.Fatalf("%s: %v", c.sql, err)
			}
			err = bin.resetOn(r.ctx, tx.Conn(), want)
			switch {
			case c.says == "" && err != nil: // undone in full
				t.Fatalf("found different: %v", err)
			case c.says != "" && err == nil:
				t.Fatal("found the same as a fresh copy")
			case c.says != "" && !strings.Contains(err.Error(), c.says):
				t.Errorf("found different for %v, want something about %q", err, c.says)
			}
		})
	}
	_ = conn.Close(r.ctx)
	if err := r.give(t, u); err != nil {
		t.Fatalf("refused after every change was rolled back: %v", err)
	}
	if _, again := r.copy(t); again != oid {
		t.Fatalf("the database was not handed on: %d, was %d", again, oid)
	}
}

// End to end, a database a test changed is refused when it is given back, and dropped; the next test gets a new copy,
// which, given back unchanged, waits for the next one. One change of the catalogs and one of the database's settings:
// each drop is a checkpoint of the whole server, and the check itself has the test above. The first is returned as
// outside Main, where Return's error says why; the second as in a run under Main, where the check goes on after Return
// and the test has ended by the time it refuses: what Main's summary prints of a refusal names the test that gave the
// database back (ForTest) and the database's name in that test.
func TestAChangedDatabaseIsRefused(t *testing.T) {
	r := newRecycleRun(t)
	for _, c := range []struct {
		name, sql, says string
		late            bool
	}{
		{"a column", `ALTER TABLE parent ADD COLUMN w int`, "catalog", false},
		{"a database setting", inDatabase(`ALTER DATABASE %I SET work_mem = '8MB'`), "database", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			bin.mu.Lock()
			bin.late = c.late
			bin.mu.Unlock()
			u, oid := r.copy(t)
			r.exec(t, u, c.sql)
			_, before, _ := bin.counts()
			err := Return(ForTest(r.ctx, t.Name()), r.own, u)
			kept := refusedSince(before)
			if c.late {
				if err != nil {
					t.Fatalf("Return did not leave the check to after it: %v", err)
				}
				err = kept
			}
			if err == nil {
				t.Fatal("handed on")
			}
			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("refused for %v, want something about %q", err, c.says)
			}
			if who := "(" + t.Name() + ", database " + databaseOf(u) + "): "; kept == nil || !strings.HasPrefix(kept.Error(), who) {
				t.Errorf("the refusal kept for the summary: %v, want it to start with %q", kept, who)
			}
			if r.exists(t, oid) {
				t.Fatal("refused but not dropped")
			}
			fresh, again := r.copy(t)
			if again == oid {
				t.Fatal("the refused database came back")
			}
			if err := r.give(t, fresh); err != nil {
				t.Fatalf("an unchanged copy refused: %v", err)
			}
			if n := r.scratches(t); n > maxWaiting {
				t.Fatalf("%d test databases left between tests", n)
			}
		})
	}
}

// At most maxWaiting databases wait between tests, counting those being checked: one more given back at once leaves
// maxWaiting, the first of which the next test gets, and none of them keeps a connection once its return is done. Return
// refuses a database Copy never gave.
func TestAtMostMaxWaitingDatabasesWait(t *testing.T) {
	r := newRecycleRun(t)
	a, oidA := r.copy(t)
	var given []string
	var oids []uint32
	for range maxWaiting {
		u, oid := r.copy(t)
		if oid == oidA || slices.Contains(oids, oid) {
			t.Fatal("two tests share a database")
		}
		given, oids = append(given, u), append(oids, oid)
	}
	for _, u := range append([]string{a}, given...) {
		if err := Return(r.ctx, r.own, u); err != nil {
			t.Fatal(err)
		}
	}
	bin.settle()
	if n := r.scratches(t); n != maxWaiting {
		t.Fatalf("%d test databases left, want the %d waiting", n, maxWaiting)
	}
	var conns int
	if err := r.admin.QueryRow(r.ctx, `SELECT count(*) FROM pg_stat_activity WHERE starts_with(datname, $1)`,
		databaseOf(r.own)+"_t_").Scan(&conns); err != nil {
		t.Fatal(err)
	}
	if conns != 0 {
		t.Fatalf("%d connections to the database waiting", conns)
	}
	if last := oids[len(oids)-1]; r.exists(t, last) {
		t.Fatalf("the database given back past the %d waiting (%d) is there", maxWaiting, last)
	}
	kept := append([]uint32{oidA}, oids[:maxWaiting-1]...) // the checks end in any order
	if _, oid := r.copy(t); !slices.Contains(kept, oid) {
		t.Fatalf("got %d, want one of those waiting (%v)", oid, kept)
	}
	if err := Return(r.ctx, r.own, a); err == nil {
		t.Fatal("a database given back twice was taken")
	}
}

// In a run under Main, Return closes the test's sessions and renames the database before it returns, and checks and
// empties it after. A Copy of the same template meanwhile does not wait for that check: it gets a new database at once,
// and the database being checked waits for the test after, never handed out before its check is done. The test's
// cleanup cancels the context it gave Return as soon as Return returns (each fixture's defer cancel()): the check goes on
// with that context's deadline but not its cancellation, and keeps the database.
func TestACopyDoesNotWaitForTheCheckUnderWay(t *testing.T) {
	r := newRecycleRun(t)
	a, oid := r.copy(t)
	r.exec(t, a, `INSERT INTO parent (v) SELECT 'p' || i FROM generate_series(1, 5) i`)
	leaked, err := pgx.Connect(r.ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	defer leaked.Close(context.Background())
	checking, release := make(chan struct{}), make(chan struct{})
	var released sync.Once
	t.Cleanup(func() { released.Do(func() { close(release) }) }) // before settle: cleanups run last first
	type checkContext struct {
		err      error
		deadline time.Time
		ok       bool
	}
	checkedWith := make(chan checkContext, 1)
	bin.checking = func(ctx context.Context) {
		close(checking)
		<-release
		d, ok := ctx.Deadline()
		checkedWith <- checkContext{ctx.Err(), d, ok}
	}
	ctx, cancel := context.WithTimeout(r.ctx, time.Minute)
	defer cancel()
	deadline, _ := ctx.Deadline()
	returned := make(chan error, 1)
	go func() { returned <- Return(ctx, r.own, a) }()
	select {
	case err := <-returned:
		if err != nil {
			t.Fatalf("refused: %v", err)
		}
	case <-time.After(time.Minute): // only a failure waits this out
		t.Fatal("Return waits for the check")
	}
	cancel()
	<-checking
	if _, err := leaked.Exec(r.ctx, `SELECT 1`); err == nil {
		t.Fatal("the session left open still works")
	}
	if c, err := pgx.Connect(r.ctx, a); err == nil {
		_ = c.Close(r.ctx)
		t.Fatal("the old name still reaches the database")
	}
	fresh, freshOid := r.copy(t) // the check is still held: Copy returning at all says it did not wait for it
	if freshOid == oid {
		t.Fatal("the database being checked was handed out")
	}
	if n := r.value(t, fresh, `SELECT count(*)::text FROM parent`); n != "0" {
		t.Fatalf("%s rows in the new database", n)
	}
	released.Do(func() { close(release) })
	if with := <-checkedWith; with.err != nil || !with.ok || !with.deadline.Equal(deadline) {
		t.Errorf("checked with a context ended %v, deadline %v (%v), want the deadline Return was given (%v) and no end",
			with.err, with.deadline, with.ok, deadline)
	}
	bin.settle()
	bin.checking = nil
	next, again := r.copy(t)
	if again != oid {
		t.Fatalf("got %d, want the database returned and checked (%d)", again, oid)
	}
	if n := r.value(t, next, `SELECT count(*)::text FROM parent`); n != "0" {
		t.Fatalf("%s rows of the last test", n)
	}
	for _, u := range []string{fresh, next} {
		if err := r.give(t, u); err != nil {
			t.Fatalf("refused: %v", err)
		}
	}
	if recycled, refused, _ := bin.counts(); recycled != 1 || refused != 0 {
		t.Fatalf("recycled %d, refused %d", recycled, refused)
	}
}

// Main's run ends only once each return under way has its database waiting for the next test or dropped: the run's
// done, which drops the run's databases after it, never meets one being checked, and no check outlives the binary.
func TestTheRunWaitsForTheReturnsUnderWay(t *testing.T) {
	r := newRecycleRun(t)
	bin.late = false // the run sets it, as in Main
	a, oid := r.copy(t)
	checking, release := make(chan struct{}), make(chan struct{})
	var released sync.Once
	t.Cleanup(func() { released.Do(func() { close(release) }) })
	bin.checking = func(context.Context) { close(checking); <-release }
	ran := make(chan int, 1)
	go func() {
		ran <- bin.run(func() int {
			if err := Return(r.ctx, r.own, a); err != nil {
				t.Errorf("refused: %v", err)
			}
			return 3
		})
	}()
	select {
	case <-checking:
	case code := <-ran: // Return refused or dropped the database before any check
		t.Fatalf("the run ended (%d) without checking the database returned", code)
	}
	select {
	case <-ran:
		t.Fatal("the run ended with a return under way")
	default:
	}
	released.Do(func() { close(release) })
	if code := <-ran; code != 3 {
		t.Fatalf("the run's exit code %d, want its tests' (3)", code)
	}
	bin.mu.Lock()
	waiting, returning, late := len(bin.waiting), len(bin.returning), bin.late
	bin.mu.Unlock()
	if waiting != 1 || returning != 0 || late {
		t.Fatalf("after the run: %d waiting, %d under way, checking after Return %v", waiting, returning, late)
	}
	var conns int
	if err := r.admin.QueryRow(r.ctx, `SELECT count(*) FROM pg_stat_activity WHERE starts_with(datname, $1)`,
		databaseOf(r.own)+"_t_").Scan(&conns); err != nil {
		t.Fatal(err)
	}
	if conns != 0 {
		t.Fatalf("%d connections to the database waiting", conns)
	}
	bin.checking = nil
	if _, again := r.copy(t); again != oid {
		t.Fatalf("got %d, want the database returned (%d)", again, oid)
	}
}

// Tests running at once that copy, fill and return databases of one template each get what a fresh copy would be, never
// a database still being checked or holding another test's rows; at most maxWaiting are left between tests, with no
// connection, and none is refused. One database goes round first, so that the tests start with one waiting and the
// template's fresh copy read.
func TestReturnsAtOnce(t *testing.T) {
	r := newRecycleRun(t)
	first, _ := r.copy(t)
	if err := r.give(t, first); err != nil {
		t.Fatalf("refused: %v", err)
	}
	t.Run("tests", func(t *testing.T) {
		for w := range 3 {
			t.Run(strconv.Itoa(w), func(t *testing.T) {
				t.Parallel()
				for range 2 {
					u, err := Copy(r.ctx, r.own, r.template)
					if err != nil {
						t.Fatal(err)
					}
					if n := r.value(t, u, `SELECT count(*)::text FROM parent`); n != "0" {
						t.Fatalf("%s rows of another test", n)
					}
					if id := r.value(t, u, `INSERT INTO parent (v) VALUES ('first') RETURNING id::text`); id != "1" {
						t.Fatalf("the first row's id %s, want 1", id)
					}
					r.exec(t, u, `INSERT INTO parent (v) SELECT 'p' || i FROM generate_series(1, 20) i`)
					if err := Return(r.ctx, r.own, u); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	})
	bin.settle()
	if _, refused, why := bin.counts(); refused != 0 {
		t.Fatalf("%d refused: %v", refused, why)
	}
	if n := r.scratches(t); n > maxWaiting {
		t.Fatalf("%d test databases left between tests", n)
	}
	var conns int
	if err := r.admin.QueryRow(r.ctx, `SELECT count(*) FROM pg_stat_activity WHERE starts_with(datname, $1)`,
		databaseOf(r.own)+"_t_").Scan(&conns); err != nil {
		t.Fatal(err)
	}
	if conns != 0 {
		t.Fatalf("%d connections to the databases waiting", conns)
	}
}
