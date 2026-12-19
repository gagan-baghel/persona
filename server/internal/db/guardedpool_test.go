package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/testkit"
)

// logSink collects what a guard logs.
type logSink struct {
	mu    sync.Mutex
	lines []string
	seen  chan struct{} // gets a value on every line
}

func newLogSink() *logSink { return &logSink{seen: make(chan struct{}, 64)} }

func (l *logSink) logf(format string, args ...any) {
	l.mu.Lock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
	l.mu.Unlock()
	select {
	case l.seen <- struct{}{}:
	default:
	}
}

func (l *logSink) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// guardedTestDB is a DB of its own on the test database with opts (and the sink's logf).
func guardedTestDB(t *testing.T, sets Sets, opts ...OpenOption) (*DB, *logSink) {
	t.Helper()
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	sink := newLogSink()
	d, err := Open(context.Background(), url, sets, append([]OpenOption{WithLogf(sink.logf)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d, sink
}

// within runs f and fails the test when it has not returned after limit: a hang is a failure, not a timeout of the
// whole binary. cancel is called first so a stuck f gets out.
func within(t *testing.T, limit time.Duration, cancel context.CancelFunc, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(limit):
		cancel()
		<-done
		t.Fatalf("still waiting after %s: the acquire hangs (#18578)", limit)
	}
}

// The deadlock of #18578 in its smallest form: a pool of one connection, a transaction holding it, and its callback
// asking the same pool for another. Strict mode refuses at once with both call sites instead of waiting for ever.
func TestGuardedPoolStrictReentrantAcquireMaxConns1(t *testing.T) {
	d, sink := guardedTestDB(t, AllSets, WithMaxConns(1), WithStrictReentrant())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var err error
	within(t, 5*time.Second, cancel, func() {
		err = reenterInsideTransaction(ctx, d)
	})
	if !errors.Is(err, ErrReentrantPoolAcquire) {
		t.Fatalf("re-entrant acquire = %v, want ErrReentrantPoolAcquire", err)
	}
	msg := err.Error()
	began, reentered, ok := strings.Cut(msg, "re-entrant acquire at:")
	if !ok || !strings.Contains(began, "transaction began at:") {
		t.Fatalf("error lacks the two call sites:\n%s", msg)
	}
	if !strings.Contains(began, "reenterInsideTransaction") || !strings.Contains(reentered, "readPoolInsideTransaction") {
		t.Fatalf("stacks do not name the transaction and the re-entrant call:\n%s", msg)
	}
	if got := d.PoolStats().ReentrantAcquireTotal; got != 1 {
		t.Fatalf("db_pool_reentrant_acquire_total = %d, want 1", got)
	}
	if !strings.Contains(sink.text(), "db_pool_reentrant_acquire_total=1") {
		t.Fatalf("no re-entry log:\n%s", sink.text())
	}
	// A real method re-entering from a conversation transaction is caught the same way.
	err = conversationTransaction(ctx, d, func(ctx context.Context, tx pgx.Tx) error {
		_, err := d.LogicalConversation(ctx, "m", "s")
		return err
	})
	if !errors.Is(err, ErrReentrantPoolAcquire) {
		t.Fatalf("LogicalConversation inside conversationTransaction = %v, want ErrReentrantPoolAcquire", err)
	}
	// The pool is whole again: nothing leaked.
	var one int
	if err := d.QueryRow(ctx, `SELECT 1`).Scan(&one); err != nil || one != 1 {
		t.Fatalf("pool after the refusals: %d, %v", one, err)
	}
}

// reenterInsideTransaction holds a transaction and reads through the pool, not the transaction, on its ctx.
func reenterInsideTransaction(ctx context.Context, d *DB) error {
	return d.TransactionContext(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1`); err != nil {
			return err
		}
		return readPoolInsideTransaction(ctx, d)
	})
}

// A named call site keeps the assertion independent of compiler closure names.
func readPoolInsideTransaction(ctx context.Context, d *DB) error {
	var n int
	return d.QueryRow(ctx, `SELECT 2`).Scan(&n)
}

// Default mode only counts and logs: the legacy WithConversationEpoch callers keep working (with a free connection).
func TestGuardedPoolReentrantDefaultModeCountsOnly(t *testing.T) {
	d, sink := guardedTestDB(t, AllSets, WithMaxConns(2))
	if err := reenterInsideTransaction(t.Context(), d); err != nil {
		t.Fatalf("default mode refused a re-entrant acquire: %v", err)
	}
	if got := d.PoolStats().ReentrantAcquireTotal; got != 1 {
		t.Fatalf("db_pool_reentrant_acquire_total = %d, want 1", got)
	}
	if !strings.Contains(sink.text(), "re-entrant acquire:") {
		t.Fatalf("no re-entry log with both stacks:\n%s", sink.text())
	}
	// A goroutine the callback leaves behind is not re-entering once the transaction ended.
	var later context.Context
	if err := d.TransactionContext(t.Context(), func(ctx context.Context, tx pgx.Tx) error { later = ctx; return nil }); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRow(later, `SELECT 1`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if got := d.PoolStats().ReentrantAcquireTotal; got != 1 {
		t.Fatalf("an ended transaction's ctx counted as re-entry: %d", got)
	}
}

// holdTheOnlyConnection borrows the pool's one connection until release is closed.
func holdTheOnlyConnection(t *testing.T, d *DB, release <-chan struct{}) <-chan struct{} {
	t.Helper()
	c, err := d.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		<-release
		c.Release()
	}()
	return gone
}

// An acquire without a deadline behind a pool that never frees a connection returns ErrPoolSaturated within the 10s
// budget, logging every holder's age and call site after 1s, instead of waiting for ever.
func TestGuardedPoolBoundedAcquireWithoutDeadline(t *testing.T) {
	testkit.Slow(t, "waits out the pool's 10 s acquire budget")
	if defaultAcquireWait != 10*time.Second || holderReportAfter != time.Second {
		t.Fatalf("budget %s, report after %s: want 10s and 1s", defaultAcquireWait, holderReportAfter)
	}
	d, sink := guardedTestDB(t, AllSets, WithMaxConns(1))
	release := make(chan struct{})
	gone := holdTheOnlyConnection(t, d, release)
	defer func() { close(release); <-gone }()
	ctx, cancel := context.WithCancel(context.Background()) // no deadline
	defer cancel()
	var err error
	var took time.Duration
	within(t, 15*time.Second, cancel, func() {
		start := time.Now()
		var n int
		err = d.QueryRow(ctx, `SELECT 1`).Scan(&n)
		took = time.Since(start)
	})
	if !errors.Is(err, ErrPoolSaturated) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("saturated acquire = %v, want ErrPoolSaturated (and DeadlineExceeded)", err)
	}
	if took < defaultAcquireWait-100*time.Millisecond || took > defaultAcquireWait+2*time.Second {
		t.Fatalf("returned after %s, want about %s", took, defaultAcquireWait)
	}
	logs := sink.text()
	if !strings.Contains(logs, "waiting acquire:") || !strings.Contains(logs, "holder 1, held") ||
		!strings.Contains(logs, "holdTheOnlyConnection") || !strings.Contains(logs, "TestGuardedPoolBoundedAcquireWithoutDeadline") {
		t.Fatalf("logs lack the holder's call site:\n%s", logs)
	}
	if !strings.Contains(logs, " waiting: an acquire has waited") {
		t.Fatalf("no report after holderReportAfter:\n%s", logs)
	}
	st := d.PoolStats()
	if st.SaturatedTotal != 1 || len(st.Pools) != 1 || len(st.Pools[0].Holders) != 1 || !strings.Contains(st.Pools[0].Holders[0].Stack, "holdTheOnlyConnection") {
		t.Fatalf("PoolStats = %+v", st)
	}
	// A ctx with its own deadline keeps it: its error is the caller's deadline, not saturation.
	dctx, dcancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer dcancel()
	var n int
	if err := d.QueryRow(dctx, `SELECT 1`).Scan(&n); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrPoolSaturated) {
		t.Fatalf("caller's deadline = %v", err)
	}
}

// PERSONA_DB_GUARD=off is a bare pool again: no re-entry refusal, no count.
func TestGuardedPoolGuardOff(t *testing.T) {
	t.Setenv("PERSONA_DB_GUARD", "off")
	d, _ := guardedTestDB(t, AllSets, WithMaxConns(2), WithStrictReentrant())
	if err := reenterInsideTransaction(t.Context(), d); err != nil {
		t.Fatalf("guard off refused: %v", err)
	}
	if st := d.PoolStats(); st.Guard || st.ReentrantAcquireTotal != 0 {
		t.Fatalf("guard off still guards: %+v", st)
	}
}

func TestGuardedPoolStrictFromEnvironment(t *testing.T) {
	t.Setenv("PERSONA_DB_STRICT_REENTRANT", "1")
	d, _ := guardedTestDB(t, AllSets, WithMaxConns(2))
	if err := reenterInsideTransaction(t.Context(), d); !errors.Is(err, ErrReentrantPoolAcquire) {
		t.Fatalf("PERSONA_DB_STRICT_REENTRANT=1: %v", err)
	}
}

// The manager's three pools: each its own application_name with AppManager as its prefix, the calls routed by their
// ctx's role, and all of them this process's (OtherManagers counts none of them, BackendPIDs has them all), while a
// second manager's connections are still told apart.
func TestGuardedPoolRolesKeepManagerIdentity(t *testing.T) {
	d, _ := guardedTestDB(t, ManagerSet, WithPoolRole(PoolForeground), WithMaxConns(3),
		WithRolePool(PoolBackground, 2), WithRolePool(PoolControl, 1))
	ctx := t.Context()
	names := map[string]string{}
	for role, c := range map[string]context.Context{"fg": ctx, "bg": Background(ctx), "ctl": Control(ctx)} {
		var name string
		if err := d.QueryRow(c, `SELECT current_setting('application_name')`).Scan(&name); err != nil {
			t.Fatal(err)
		}
		names[role] = name
	}
	want := map[string]string{"fg": AppManager + ":fg", "bg": AppManager + ":bg", "ctl": AppManager + ":ctl"}
	for role, name := range want {
		if names[role] != name || !strings.HasPrefix(names[role], AppManager) {
			t.Fatalf("role %s ran on %q, want %q", role, names[role], name)
		}
	}
	st := d.PoolStats()
	var sizes []int32
	for _, p := range st.Pools {
		sizes = append(sizes, p.MaxConns)
	}
	if !slices.Equal(sizes, []int32{3, 2, 1}) || st.Pools[0].Role != "fg" || st.Pools[1].Role != "bg" || st.Pools[2].Role != "ctl" {
		t.Fatalf("pools = %+v", st.Pools)
	}
	if n, err := d.OtherManagers(ctx); err != nil || n != 0 {
		t.Fatalf("OtherManagers counts this process's own pools: %d, %v", n, err)
	}
	var mine []int32
	if err := d.QueryRow(Control(ctx), `SELECT array_agg(pid) FROM pg_stat_activity WHERE datname = current_database() AND application_name LIKE $1 || ':%'`, AppManager).Scan(&mine); err != nil {
		t.Fatal(err)
	}
	pids := d.BackendPIDs()
	for _, pid := range mine {
		if !slices.Contains(pids, pid) {
			t.Fatalf("BackendPIDs %v misses %d of %v", pids, pid, mine)
		}
	}
	other, _ := guardedTestDB(t, ManagerSet)
	if n, err := d.OtherManagers(ctx); err != nil || n < 1 {
		t.Fatalf("a second manager is not seen: %d, %v", n, err)
	}
	if n, err := other.OtherManagers(ctx); err != nil || n < 3 {
		t.Fatalf("the second manager does not see the three pools: %d, %v", n, err)
	}
	// AgedIdleInTx sees this process's transaction left open, on the control pool.
	err := d.TransactionContext(ctx, func(txCtx context.Context, tx pgx.Tx) error {
		var pid int32
		if err := tx.QueryRow(txCtx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
			return err
		}
		list, err := d.AgedIdleInTx(ctx, 0)
		if err != nil {
			return err
		}
		for _, x := range list {
			if x.PID == pid && x.Application == AppManager+":fg" {
				return nil
			}
		}
		return fmt.Errorf("AgedIdleInTx %+v misses the open transaction of %d", list, pid)
	})
	if err != nil {
		t.Fatal(err)
	}
	if c, err := d.CheckPoolCapacity(ctx); err != nil || c.MaxConnections <= 0 || c.Wanted != 6 {
		t.Fatalf("capacity = %+v, %v", c, err)
	}
}

// An application_name the database_url sets keeps its name and gets the role's suffix.
func TestGuardedPoolRoleSuffixOnConfiguredName(t *testing.T) {
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	d, err := Attach(t.Context(), url+sep+"application_name="+AppManager+"-custom", ManagerSet, WithRolePool(PoolBackground, 1), WithPoolRole(PoolForeground))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var name string
	if err := d.QueryRow(Background(t.Context()), `SELECT current_setting('application_name')`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != AppManager+"-custom:bg" {
		t.Fatalf("application_name = %q", name)
	}
}
