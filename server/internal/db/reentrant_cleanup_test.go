package db

import (
	"context"
	"os"
	"testing"
	"time"
)

func openStrictSingleConnDB(t *testing.T, sets Sets) *DB {
	t.Helper()
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	// Ensure migrations are applied via normal open(t) first so single-conn pool starts clean.
	_ = open(t)
	d, err := Open(t.Context(), url, sets, WithMaxConns(1), WithStrictReentrant(), WithDefaultAcquireWait(3*time.Second))
	if err != nil {
		t.Fatalf("Open(MaxConns=1, StrictReentrant): %v", err)
	}
	t.Cleanup(d.Close)
	return d
}

// TestSetTodoDecisionSupersedesNoReentryUnderMaxConns1 proves SetTodoDecisionSupersedes no
// longer holds a pooled *pgxpool.Conn while calling ListTodoDecisions (#18578).
func TestSetTodoDecisionSupersedesNoReentryUnderMaxConns1(t *testing.T) {
	d := openStrictSingleConnDB(t, AllSets)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	todoID := "todo_supersede_pr3"
	if err := d.CreateTodo(ctx, TodoRow{ID: todoID, Title: "Supersede test", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTodo(context.Background(), todoID) })

	d1 := TodoDecisionRow{ID: "dec_1", TodoID: todoID, Source: DecisionManual, Question: "Q1", Choice: "A", CreatedAt: now}
	d2 := TodoDecisionRow{ID: "dec_2", TodoID: todoID, Source: DecisionManual, Question: "Q1", Choice: "B", CreatedAt: now.Add(time.Second)}
	if _, err := d.InsertTodoDecision(ctx, d1); err != nil {
		t.Fatal(err)
	}
	if _, err := d.InsertTodoDecision(ctx, d2); err != nil {
		t.Fatal(err)
	}

	got, err := d.SetTodoDecisionSupersedes(ctx, todoID, d2.ID, d1.ID, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("SetTodoDecisionSupersedes under MaxConns=1: %v", err)
	}
	if got.ID != d2.ID || got.SupersedesID != d1.ID {
		t.Fatalf("got decision %+v, want supersedes %q", got, d1.ID)
	}
	if n := d.PoolStats().ReentrantAcquireTotal; n != 0 {
		t.Fatalf("ReentrantAcquireTotal = %d, want 0", n)
	}
}

// TestLockKeyRotationUsesDedicatedNonPooledConnUnderMaxConns1 proves LockKeyRotation does not
// occupy the DB pool (so queries and OtherManagers succeed under MaxConns=1 while held).
func TestLockKeyRotationUsesDedicatedNonPooledConnUnderMaxConns1(t *testing.T) {
	d := openStrictSingleConnDB(t, AllSets)
	ctx := t.Context()

	lock, err := d.LockKeyRotation(ctx, 2*time.Second)
	if err != nil {
		t.Fatalf("LockKeyRotation: %v", err)
	}
	defer lock.Release()

	// The single pooled slot must remain completely free while LockKeyRotation is held.
	if st := d.PoolStats().Pools[0]; st.Acquired != 0 {
		t.Fatalf("pool acquired = %d while holding LockKeyRotation, want 0", st.Acquired)
	}
	var one int
	if err := d.QueryRow(ctx, `SELECT 1`).Scan(&one); err != nil || one != 1 {
		t.Fatalf("pooled query while holding LockKeyRotation failed: one=%d err=%v", one, err)
	}
	// Dedicated lock connection PID must be registered in d.pids so OtherManagers does not count itself.
	other, err := d.OtherManagers(ctx)
	if err != nil {
		t.Fatalf("OtherManagers: %v", err)
	}
	if other != 0 {
		t.Fatalf("OtherManagers = %d while holding dedicated LockKeyRotation conn, want 0", other)
	}
}

// TestLockManagerMoveUsesDedicatedNonPooledConnUnderMaxConns1 proves LockManagerMove uses a
// dedicated non-pooled connection and leaves the MaxConns=1 pool free while held.
func TestLockManagerMoveUsesDedicatedNonPooledConnUnderMaxConns1(t *testing.T) {
	d := openStrictSingleConnDB(t, AllSets)
	ctx := t.Context()

	unlock, err := d.LockManagerMove(ctx, 2*time.Second)
	if err != nil {
		t.Fatalf("LockManagerMove: %v", err)
	}
	defer unlock()

	if st := d.PoolStats().Pools[0]; st.Acquired != 0 {
		t.Fatalf("pool acquired = %d while holding LockManagerMove, want 0", st.Acquired)
	}
	var one int
	if err := d.QueryRow(ctx, `SELECT 1`).Scan(&one); err != nil || one != 1 {
		t.Fatalf("pooled query while holding LockManagerMove failed: one=%d err=%v", one, err)
	}
}
