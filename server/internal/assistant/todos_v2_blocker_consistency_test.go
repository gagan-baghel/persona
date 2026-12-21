//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func TestTodosV2BlockerExternalPRCaseInsensitiveFastPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"HTTPS://GitHub.COM/Owner/Repo/pull/42/", "https://github.com/Owner/Repo/pull/42"},
		{"  http://GitLab.Example.COM:8443/Group/Proj/-/merge_requests/7/ ", "http://gitlab.example.com:8443/Group/Proj/-/merge_requests/7"},
		{"https://github.com/example/repo/pull/101", "https://github.com/example/repo/pull/101"},
		{"todo_abc", "todo_abc"},
		{"github.com/example/repo", "github.com/example/repo"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := normalizeTodoBlockerPRRef(tc.in); got != tc.want {
			t.Errorf("normalizeTodoBlockerPRRef(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	st := newMemBlockerStore()
	s, _ := newQuietServiceOn(t, st)
	s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}

	ctx := context.Background()
	task := mustCreateTodo(t, ctx, s, "Downstream task", "Wait for mixed-case external PR")

	// Simulate a legacy/historical mixed-case external_pr blocker row persisted in storage.
	legacyURL := "https://github.com/Owner/Repo/pull/42"
	mustUpsertTodoBlocker(t, ctx, st, db.TodoBlockerRow{
		ID: "blk_legacy_mixed", TodoID: task.ID, Kind: todoBlockerKindPRMerged,
		TargetRef: legacyURL, State: db.TodoBlockerStateActive,
	})

	var mu sync.Mutex
	var unblocked []string
	s.setTodoBlockerUnblockedHook(func(_ context.Context, todoID string) {
		mu.Lock()
		unblocked = append(unblocked, todoID)
		mu.Unlock()
	})

	// Event-driven fast path arrives with lowercase PR URL.
	sum, err := s.reconcileTodoBlockersForPR(ctx, TodoPRStatus{
		URL:   "https://github.com/owner/repo/pull/42",
		State: "merged", CheckedAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("reconcileTodoBlockersForPR: %v", err)
	}
	if !reflect.DeepEqual(sum.ResolvedIDs, []string{"blk_legacy_mixed"}) {
		t.Fatalf("expected legacy mixed-case blocker to resolve, got %+v", sum)
	}
	if !reflect.DeepEqual(sum.UnblockedTodoIDs, []string{task.ID}) {
		t.Fatalf("expected task to unblock on fast path, got %+v", sum)
	}
	mu.Lock()
	gotHook := slices.Clone(unblocked)
	mu.Unlock()
	if !reflect.DeepEqual(gotHook, []string{task.ID}) {
		t.Fatalf("expected unblocked hook for %s, got %v", task.ID, gotHook)
	}
}

func TestTodosV2BlockerBatchUnblockDeduplicatesSweep(t *testing.T) {
	st := newMemBlockerQueueStore()
	s, _ := newQuietServiceOn(t, st)
	s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
	s.briefsOptional = true

	ctx := context.Background()
	sharedPR := "https://github.com/example/repo/pull/77"

	// Measure the exact number of TaskPlansQueued calls performed by one sweepAdmissionQueue pass.
	st.sweeps.Store(0)
	s.sweepAdmissionQueue(ctx)
	perSweep := st.sweeps.Load()
	if perSweep <= 0 {
		t.Fatalf("expected one sweepAdmissionQueue pass to query TaskPlansQueued, got %d", perSweep)
	}

	// Avoid shelling out to gh CLI during the open-PR observation below.
	s.setTodoBlockerPRFetcher(func(_ context.Context, _ string) (todoBlockerPRFact, bool) {
		return todoBlockerPRFact{}, false
	})

	var todoIDs []string
	for _, title := range []string{"Batch A", "Batch B", "Batch C"} {
		td := mustCreateTodo(t, ctx, s, title, "Blocked on shared PR")
		todoIDs = append(todoIDs, td.ID)
		mustAddTodoBlocker(t, ctx, s, td.ID, todoBlockerKindPRMerged, sharedPR, "")
	}
	slices.Sort(todoIDs)

	var mu sync.Mutex
	var hooked []string
	s.setTodoBlockerUnblockedHook(func(_ context.Context, todoID string) {
		mu.Lock()
		hooked = append(hooked, todoID)
		mu.Unlock()
	})

	// Open PR observation resolves nothing -> zero sweeps.
	st.sweeps.Store(0)
	openSum, err := s.reconcileTodoBlockersForPR(ctx, TodoPRStatus{URL: sharedPR, State: "open", CheckedAt: time.Now()})
	if err != nil {
		t.Fatalf("reconcile open PR: %v", err)
	}
	if len(openSum.UnblockedTodoIDs) != 0 || st.sweeps.Load() != 0 {
		t.Fatalf("expected 0 unblocked and 0 sweeps for open PR, got sum=%+v sweeps=%d", openSum, st.sweeps.Load())
	}

	// Merged PR observation unblocks all 3 to-dos in one pass -> 3 hooks fired, exactly 1 sweep.
	st.sweeps.Store(0)
	mergedSum, err := s.reconcileTodoBlockersForPR(ctx, TodoPRStatus{URL: sharedPR, State: "merged", CheckedAt: time.Now()})
	if err != nil {
		t.Fatalf("reconcile merged PR: %v", err)
	}
	if !reflect.DeepEqual(mergedSum.UnblockedTodoIDs, todoIDs) {
		t.Fatalf("UnblockedTodoIDs = %v, want %v", mergedSum.UnblockedTodoIDs, todoIDs)
	}
	mu.Lock()
	gotHooked := slices.Clone(hooked)
	mu.Unlock()
	slices.Sort(gotHooked)
	if !reflect.DeepEqual(gotHooked, todoIDs) {
		t.Fatalf("unblocked hooks = %v, want %v", gotHooked, todoIDs)
	}
	if gotSweeps := st.sweeps.Load(); gotSweeps != perSweep {
		t.Fatalf("expected exactly 1 admission queue sweep (%d queries) for batch unblock of %d todos, got %d",
			perSweep, len(todoIDs), gotSweeps)
	}

	// Single-item DELETE cancellation still triggers an immediate admission queue sweep once upon unblock.
	singleTodo := mustCreateTodo(t, ctx, s, "Single delete unblock", "Blocked on PR")
	row := mustAddTodoBlocker(t, ctx, s, singleTodo.ID, todoBlockerKindPRMerged, "https://github.com/example/repo/pull/88", "")
	st.sweeps.Store(0)
	w := doBlockerHTTP(s, http.MethodDelete, "/api/v1/todos/"+singleTodo.ID+"/blockers/"+row.ID, "full", "")
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE single blocker: status=%d body=%s", w.Code, w.Body.String())
	}
	if gotSweeps := st.sweeps.Load(); gotSweeps != perSweep {
		t.Fatalf("expected 1 immediate sweep (%d queries) on single DELETE unblock, got %d", perSweep, gotSweeps)
	}
}
