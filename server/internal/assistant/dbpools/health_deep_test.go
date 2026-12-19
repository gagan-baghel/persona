package dbpools

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// healthDeepStore is a store that answers the deep-health probe: its pools and its SELECT 1.
type healthDeepStore struct {
	pools            []db.PoolStat
	ping             error
	lockWaits        []db.LockWait
	lockNotAvailable int64
}

func (s healthDeepStore) QueryRow(context.Context, string, ...any) pgx.Row { return healthPing{s.ping} }
func (s healthDeepStore) PoolStats() db.PoolStatsReport {
	return db.PoolStatsReport{Pools: s.pools, LockNotAvailableTotal: s.lockNotAvailable}
}
func (s healthDeepStore) AgedIdleInTx(context.Context, time.Duration) ([]db.IdleInTx, error) {
	return nil, nil
}
func (s healthDeepStore) LockWaits(context.Context, time.Duration) ([]db.LockWait, error) {
	return s.lockWaits, nil
}

type healthPing struct{ err error }

func (p healthPing) Scan(dest ...any) error {
	if p.err != nil {
		return p.err
	}
	*dest[0].(*int) = 1
	return nil
}

// The manager's report names its pools by their closed roles and a failed probe by a closed code beside the driver's
// words (#18792).
func TestHealthDeepReportTypesRolesAndFailures(t *testing.T) {
	ctx := t.Context()
	rep := HealthDeep(ctx, healthDeepStore{pools: []db.PoolStat{
		{Role: db.PoolForeground.String(), MaxConns: 2, Acquired: 2, Waiting: 1},
		{Role: db.PoolControl.String(), MaxConns: 2},
	}, lockWaits: []db.LockWait{{PID: 42, Application: "persona-manager:fg", Age: 250 * time.Millisecond, WaitEvent: "transactionid", Query: "SELECT ... FOR UPDATE"}}, lockNotAvailable: 2}, nil)
	if len(rep.Pools) != 2 || rep.Pools[0].Role != assistantwire.PoolRoleForeground || !rep.Pools[0].Saturated ||
		rep.Pools[1].Role != assistantwire.PoolRoleControl || rep.Pools[1].Saturated {
		t.Fatalf("pools: %+v", rep.Pools)
	}
	if rep.OK || !rep.DBReachable || rep.DBError != "" {
		t.Fatalf("a saturated foreground pool on a reachable database: %+v", rep)
	}
	if rep.DBLockWaiting != 1 || rep.DBLockNotAvailableTotal != 2 || len(rep.DBLockWaitRows) != 1 ||
		rep.DBLockWaitRows[0].PID != 42 || rep.DBLockWaitRows[0].WaitEvent != "transactionid" || rep.DBLockWaitRows[0].AgeSeconds != 0.25 {
		t.Fatalf("lock telemetry: %+v", rep)
	}

	rep = HealthDeep(ctx, healthDeepStore{ping: fmt.Errorf("select 1: %w", context.DeadlineExceeded)}, nil)
	if rep.OK || rep.DBReachable || rep.DBError != assistantwire.HealthDBTimeout || rep.DBErrorMessage == "" {
		t.Fatalf("a ping past its deadline: %+v", rep)
	}

	// No database store (none yet, a test's fake): the bare report, with the extensions' lease age all the same.
	rep = HealthDeep(ctx, nil, leaseAge(1500*time.Millisecond))
	if !rep.OK || !rep.DBReachable || rep.Pools != nil || rep.ExtensionLeaseRenewAgeSeconds != 1.5 {
		t.Fatalf("no database store: %+v", rep)
	}
}

type leaseAge time.Duration

func (a leaseAge) ExtensionLeaseRenewAge() time.Duration { return time.Duration(a) }
