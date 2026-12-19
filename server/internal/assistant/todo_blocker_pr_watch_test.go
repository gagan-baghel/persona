//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func TestTodoBlockerPRWatchDoesNotWaitForForge(t *testing.T) {
	st := newMemBlockerStore()
	s, _ := newQuietServiceOn(t, st)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const slowPR, fastPR = "https://github.com/example/repo/pull/103", "https://github.com/example/repo/pull/104"
	for _, pr := range []string{slowPR, fastPR} {
		item := mustCreateTodo(t, ctx, s, "Wait for upstream", "")
		mustAddTodoBlocker(t, ctx, s, item.ID, todoBlockerKindPRMerged, pr, "")
	}
	slowStarted, releaseSlow, watchReturned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s.setTodoBlockerPRFetcher(func(ctx context.Context, ref string) (todoBlockerPRFact, bool) {
		if ref == slowPR {
			close(slowStarted)
			select {
			case <-releaseSlow:
			case <-ctx.Done():
				return todoBlockerPRFact{}, false
			}
		}
		return todoBlockerPRFact{URL: ref, State: "merged", CheckedAt: time.Now()}, true
	})
	go func() {
		s.superviseWatch(ctx, time.Now())
		close(watchReturned)
	}()
	for _, done := range []<-chan struct{}{slowStarted, watchReturned} {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("supervision waited for the slow external PR")
		}
	}
	waitForCondition(t, 3*time.Second, "independent PR to clear its blocker", func() bool {
		rows, _ := st.ListActiveTodoBlockersByTarget(ctx, fastPR)
		return len(rows) == 0
	})
	close(releaseSlow)
	waitForCondition(t, 3*time.Second, "observer to finish", func() bool { return !s.blockerReconcile.sweep.Load() })
	if active, err := st.ListActiveTodoBlockers(ctx); err != nil || len(active) != 0 {
		t.Fatalf("terminal PR facts left blockers active: %+v, %v", active, err)
	}
}

func TestTodoBlockerReconcilePostgresConcurrentObservationsWakeOnce(t *testing.T) {
	st := todoTestDB(t)
	s, _ := newQuietServiceOn(t, st)
	ctx := t.Context()
	const pr = "https://github.com/example/repo/pull/105"
	todo := mustCreateTodo(t, ctx, s, "Wait for upstream", "")
	row := mustAddTodoBlocker(t, ctx, s, todo.ID, todoBlockerKindPRMerged, pr, "")
	var wakes, resolved atomic.Int32
	s.setTodoBlockerUnblockedHook(func(context.Context, string) { wakes.Add(1) })
	var observers sync.WaitGroup
	for range 8 {
		observers.Go(func() {
			sum, err := s.reconcileTodoBlockersForPR(ctx, TodoPRStatus{URL: pr, State: "merged", CheckedAt: time.Now()})
			if err != nil {
				t.Error(err)
			}
			resolved.Add(int32(len(sum.ResolvedIDs)))
		})
	}
	observers.Wait()
	got, err := st.ListTodoBlockersByTodo(ctx, todo.ID)
	if err != nil || len(got) != 1 || got[0].ID != row.ID || got[0].State != db.TodoBlockerStateSatisfied || resolved.Load() != 1 || wakes.Load() != 1 {
		t.Fatalf("expected one committed resolution and one wake: rows=%+v resolved=%d wakes=%d err=%v", got, resolved.Load(), wakes.Load(), err)
	}
}

func TestTodoBlockerNewWaitIgnoresEarlierMergeObservationPostgres(t *testing.T) {
	ctx := t.Context()
	st := todoTestDB(t)
	s, _ := newQuietServiceTimed(t, st, heldSuperviseTimings())
	item := createRequestAndPiece(t, s, "conv1", "Wait for a fresh close", "", "", nil)
	const pr = "https://github.com/example/app/pull/104"
	observe := func(state string, at time.Time, resolved int) {
		t.Helper()
		sum, err := s.reconcileTodoBlockersForPR(ctx, TodoPRStatus{URL: pr, State: state, CheckedAt: at})
		if err != nil || len(sum.ResolvedIDs) != resolved {
			t.Fatalf("observing %s at %v resolved %v, want %d, err=%v", state, at, sum.ResolvedIDs, resolved, err)
		}
	}
	first := mustAddTodoBlocker(t, ctx, s, item.ID, todoBlockerKindPRMerged, pr, "")
	observe("merged", first.CreatedAt.Add(-time.Microsecond), 0)
	observe("closed", first.CreatedAt.Add(time.Microsecond), 0)
	observe("merged", first.CreatedAt.Add(2*time.Microsecond), 1)
	if _, err := s.finishExplicitBlocker(ctx, first.TodoID, first.ID, false); err != nil {
		t.Fatal(err)
	}
	observe("open", first.CreatedAt.Add(3*time.Microsecond), 0)
}
