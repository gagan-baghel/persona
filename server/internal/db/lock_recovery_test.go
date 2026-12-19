package db

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// TestPoolStatementTimeoutRecovery proves a runaway statement is cancelled and
// its only pooled connection is immediately reusable.
func TestPoolStatementTimeoutRecovery(t *testing.T) {
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	d, err := Open(ctx, url, ManagerSet, WithMaxConns(1), WithStatementTimeout(100*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var one int
	err = d.QueryRow(ctx, `SELECT pg_sleep(1)`).Scan(&one)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "57014" {
		t.Fatalf("statement timeout error = %v, want SQLSTATE 57014", err)
	}
	if got := d.PoolStats().Pools[0].Acquired; got != 0 {
		t.Fatalf("acquired connections after statement timeout = %d, want 0", got)
	}
	if err := d.QueryRow(ctx, `SELECT 42`).Scan(&one); err != nil || one != 42 {
		t.Fatalf("pool did not recover after statement timeout: one=%d err=%v", one, err)
	}
}

// TestPoolLockWaitMetricsAndRecovery exposes an actual row-lock wait on the
// control pool, counts both lock_timeout and NOWAIT refusal, and proves the
// foreground pool recovers without using a timeout as a substitute for rollback.
func TestPoolLockWaitMetricsAndRecovery(t *testing.T) {
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	d, err := Open(ctx, url, ManagerSet,
		WithPoolRole(PoolForeground), WithMaxConns(1), WithRolePool(PoolControl, 1),
		WithSessionTimeouts(2*time.Second, 500*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.AdoptConversation(ctx, "server", "lock-metrics", "lock-source", "claude", "history-1"); err != nil {
		t.Fatal(err)
	}
	blocker, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close(context.Background())
	blockingTx, err := blocker.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blockingTx.Rollback(context.Background())
	var epoch int64
	if err := blockingTx.QueryRow(ctx, `SELECT epoch FROM logical_conversations WHERE machine_id='server' AND session_id='lock-metrics' FOR UPDATE`).Scan(&epoch); err != nil {
		t.Fatal(err)
	}

	waitDone := make(chan error, 1)
	go func() {
		var got int64
		waitDone <- d.QueryRow(ctx, `SELECT epoch FROM logical_conversations WHERE machine_id='server' AND session_id='lock-metrics' FOR UPDATE`).Scan(&got)
	}()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	var waits []LockWait
	for len(waits) == 0 {
		select {
		case err := <-waitDone:
			t.Fatalf("lock wait ended before it was observed: %v", err)
		case <-ticker.C:
			waits, err = d.LockWaits(Control(ctx), 0)
			if err != nil {
				t.Fatalf("LockWaits: %v", err)
			}
		case <-deadline.C:
			t.Fatal("timed out waiting for the row-lock metric")
		}
	}
	if waits[0].PID == 0 || waits[0].Application != AppManager+":fg" || waits[0].WaitEvent == "" || waits[0].Age < 0 {
		t.Fatalf("lock wait row = %+v", waits[0])
	}
	stats := d.PoolStats()
	if stats.LockNotAvailableTotal != 0 || len(stats.Pools) != 2 || stats.Pools[0].Acquired != 1 {
		t.Fatalf("pool stats during lock wait = %+v", stats)
	}

	err = <-waitDone
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("lock wait error = %v, want SQLSTATE 55P03", err)
	}
	if got := d.PoolStats().LockNotAvailableTotal; got != 1 {
		t.Fatalf("lock-not-available total after lock_timeout = %d, want 1", got)
	}
	if got := d.PoolStats().Pools[0].Acquired; got != 0 {
		t.Fatalf("acquired foreground connections after lock_timeout = %d, want 0", got)
	}
	var one int
	if err := d.QueryRow(ctx, `SELECT 1`).Scan(&one); err != nil || one != 1 {
		t.Fatalf("foreground pool did not recover after lock_timeout: one=%d err=%v", one, err)
	}

	// NOWAIT failures are counted too: these were the incident's visible errors.
	err = d.BeginConversationSwitch(ctx, "server", "lock-metrics", ConversationSwitch{
		OperationID: "locked-switch", ExpectedEpoch: 1, SourceSegment: "lock-source", Request: json.RawMessage(`{}`),
	})
	if !errors.Is(err, ErrConversationSwitchBusy) {
		t.Fatalf("BeginConversationSwitch under held row = %v, want ErrConversationSwitchBusy", err)
	}
	if got := d.PoolStats().LockNotAvailableTotal; got != 2 {
		t.Fatalf("lock-not-available total after NOWAIT = %d, want 2", got)
	}
	if waits, err = d.LockWaits(Control(ctx), 0); err != nil || len(waits) != 0 {
		t.Fatalf("completed NOWAIT refusal remained a lock wait: waits=%+v err=%v", waits, err)
	}
	if err := blockingTx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	// Once the blocker ends, the same switch transaction can begin and cancel
	// cleanly, proving both lock release and conversation consistency.
	err = d.BeginConversationSwitch(ctx, "server", "lock-metrics", ConversationSwitch{
		OperationID: "released-switch", ExpectedEpoch: 1, SourceSegment: "lock-source", Request: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("BeginConversationSwitch after release: %v", err)
	}
	cancelled, err := d.CancelConversationSwitch(ctx, "server", "lock-metrics", "released-switch", 1, "test cleanup")
	if err != nil || !cancelled {
		t.Fatalf("CancelConversationSwitch after release: cancelled=%v err=%v", cancelled, err)
	}
	c, err := d.LogicalConversation(ctx, "server", "lock-metrics")
	if err != nil || c == nil || c.Switch != nil || c.Epoch != 1 {
		t.Fatalf("conversation after released switch cleanup: c=%+v err=%v", c, err)
	}
}
