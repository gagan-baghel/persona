// Package pooltest provides fixtures for manager database pool isolation tests.
//
//persona:layer testkit
package pooltest

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

// Roles records store calls and stalls any foreground call while the foreground pool is held.
type Roles struct {
	mu   sync.Mutex
	ops  map[string][]db.PoolRole
	held bool
}

func NewRoles() *Roles {
	return &Roles{ops: make(map[string][]db.PoolRole), held: true}
}

func (r *Roles) Record(ctx context.Context, op string) error {
	role := db.PoolRoleFromContext(ctx)
	r.mu.Lock()
	r.ops[op] = append(r.ops[op], role)
	block := r.held && role != db.PoolBackground
	r.mu.Unlock()
	if block {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func (r *Roles) Saw(op string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.ops[op]) > 0
}

func (r *Roles) Require(t *testing.T, want db.PoolRole, ops ...string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, op := range ops {
		roles := r.ops[op]
		if len(roles) == 0 || slices.ContainsFunc(roles, func(role db.PoolRole) bool { return role != want }) {
			t.Errorf("%s used %v, want only %v", op, roles, want)
		}
	}
}

func (r *Roles) AllowForeground() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.ops)
	r.held = false
}

func (r *Roles) HoldForeground() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.ops)
	r.held = true
}

// StartLoop gives a worker a foreground context with cleanup that waits for the worker to exit.
func StartLoop(t *testing.T, loop func(context.Context)) {
	t.Helper()
	ctx, cancel := context.WithCancel(db.WithRole(t.Context(), db.PoolForeground))
	done := make(chan struct{})
	go func() {
		defer close(done)
		loop(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func OpenManager(t *testing.T) *db.DB {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	url, cleanup, err := dbtest.Own(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	database, err := db.Open(t.Context(), url, db.ManagerSet,
		db.WithPoolRole(db.PoolForeground), db.WithMaxConns(1),
		db.WithRolePool(db.PoolBackground, 1), db.WithRolePool(db.PoolControl, 1),
		db.WithLogf(t.Logf))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	return database
}

// HoldForeground takes the sole foreground connection after the service's setup has finished.
func HoldForeground(t *testing.T, database *db.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- database.Transaction(db.WithRole(ctx, db.PoolForeground), func(pgx.Tx) error {
			close(held)
			<-release
			return nil
		})
	}()
	select {
	case <-held:
		t.Cleanup(func() {
			defer cancel()
			close(release)
			if err := <-done; err != nil {
				t.Errorf("foreground holder transaction: %v", err)
			}
		})
	case err := <-done:
		cancel()
		t.Fatalf("could not hold the foreground connection: %v", err)
	}
}

// SourceSync observes the extension calls made during a source-sync sweep.
type SourceSync struct{ Roles *Roles }

func (s SourceSync) SourceSyncIncidents(ctx context.Context) ([]connectorwire.SyncIncident, error) {
	return nil, s.Roles.Record(ctx, "SourceSyncIncidents")
}

func (s SourceSync) QueueSourceSyncNotices(ctx context.Context, _ time.Time, _ func(connectorwire.SyncNotice) assistantwire.Notification) error {
	return s.Roles.Record(ctx, "QueueSourceSyncNotices")
}

// SourceOutbox observes the outbox operations made during a source-sync sweep.
type SourceOutbox struct{ Roles *Roles }

func (o SourceOutbox) OutboxAdd(context.Context, db.OutboxItem, int, time.Time) error { return nil }
func (o SourceOutbox) OutboxItemsAfter(context.Context, int64, int) ([]db.OutboxItem, error) {
	return nil, nil
}
func (o SourceOutbox) OutboxCount(ctx context.Context) (int, error) {
	return 0, o.Roles.Record(ctx, "OutboxCount")
}
func (o SourceOutbox) OutboxDone(context.Context, []string) error { return nil }
func (o SourceOutbox) OutboxDropSourcePushes(ctx context.Context, _ string, _ time.Time, _ []string) error {
	return o.Roles.Record(ctx, "OutboxDropSourcePushes")
}
