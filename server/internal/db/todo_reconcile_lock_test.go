package db

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type stalledReconcileUnlockSession struct {
	*pgx.Conn
	rpcCalled chan struct{}
	unblock   chan struct{}
}

func (s *stalledReconcileUnlockSession) Exec(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error) {
	if strings.Contains(query, "pg_advisory_unlock") {
		close(s.rpcCalled)
		<-s.unblock
		return pgconn.CommandTag{}, errors.New("stalled unlock RPC")
	}
	return s.Conn.Exec(ctx, query, args...)
}

func TestTodoReconcileLockCloseWithoutUnlockRPCReleasesRealPostgresLock(t *testing.T) {
	first := open(t)
	second := connectTestDB(t)
	rpcCalled, unblock := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-unblock:
		default:
			close(unblock)
		}
	}()
	first.reconcileDecisionDial = func(ctx context.Context) (reconcileDecisionSession, func(context.Context), error) {
		conn, closeConn, err := first.dialDedicatedConnContext(ctx, "reconcile-test")
		if err != nil {
			return nil, nil, err
		}
		closeAfterDeadline := func(closeCtx context.Context) {
			<-closeCtx.Done() // deterministic blocked Terminate: release must remain bounded by the supplied context
			actual, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			closeConn(actual)
		}
		return &stalledReconcileUnlockSession{Conn: conn, rpcCalled: rpcCalled, unblock: unblock}, closeAfterDeadline, nil
	}
	unlock, err := first.LockTodoReconcileDecision(context.Background(), "todo_lock", "rcp_lock")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	_, err = second.LockTodoReconcileDecision(ctx, "todo_lock", "rcp_lock")
	cancel()
	if !errors.Is(err, ErrTodoReconcileDecisionBusy) {
		t.Fatalf("second lock while held err=%v, want busy", err)
	}
	done := make(chan struct{})
	started := time.Now()
	go func() {
		unlock()
		close(done)
	}()
	select {
	case <-rpcCalled:
		close(unblock)
		<-done
		t.Fatal("close issued an unlock RPC")
	case <-done:
		if elapsed := time.Since(started); elapsed < 1500*time.Millisecond || elapsed > 4*time.Second {
			t.Fatalf("blocked close released capacity outside its deadline: %v", elapsed)
		}
	case <-time.After(4 * time.Second):
		close(unblock)
		t.Fatal("real session close stalled beyond its deadline")
	}
	// Reacquisition is evidence that Close released the real PostgreSQL advisory lock and its process capacity slot.
	secondUnlock, err := second.LockTodoReconcileDecision(context.Background(), "todo_lock", "rcp_lock")
	if err != nil {
		t.Fatalf("lock after real close: %v", err)
	}
	secondUnlock()
}
