//go:build !assistant_shard || assistant_todo

package assistant

import (
	"strings"
	"testing"
	"time"
)

func TestTodoBlockerReceiptReplaysAfterCommitPostgres(t *testing.T) {
	ctx := t.Context()
	st := todoTestDB(t)
	s, f := newQuietServiceTimed(t, st, heldSuperviseTimings())
	item := createRequestAndPiece(t, s, "conv1", "Wait for review", "", "", nil)
	const pr = "https://github.com/example/app/pull/102"
	mustAddTodoBlocker(t, ctx, s, item.ID, todoBlockerKindPRMerged, pr, "")
	fact := todoBlockerPRFact{URL: pr, State: "merged", Merged: true, CheckedAt: time.Now()}
	s.blockerReconcile.mu.Lock()
	now := time.Now()
	s.blockerReconcile.prs.record(pr, fact, true, now, now)
	summary, _, err := s.observeBlockerRows(ctx, st, pr)
	s.blockerReconcile.mu.Unlock()
	if err != nil || len(summary.ResolvedIDs) != 1 || len(sendsToConversation(f, "conv1")) != 0 {
		t.Fatalf("expected the commit before any delivery: %+v, err=%v", summary, err)
	}
	// Replace the service before it can queue the wake, with no After edge for the legacy sweep to find.
	restarted, after := newQuietServiceTimed(t, st, heldSuperviseTimings())
	if _, err := restarted.ReconcileTodoBlockers(ctx, ""); err != nil {
		t.Fatal(err)
	}
	sendV2WakeupDigest(t, restarted)
	if got := wakeupDigests(after, "conv1", item.ID, "blockers_unblocked"); len(got) != 1 || !strings.Contains(got[0], pr) {
		t.Fatalf("expected one replayed wake mentioning the PR, got %q", got)
	}
	again, last := newQuietServiceTimed(t, st, heldSuperviseTimings())
	if _, err := again.ReconcileTodoBlockers(ctx, ""); err != nil {
		t.Fatal(err)
	}
	sendV2WakeupDigest(t, again)
	if got := wakeupDigests(last, "conv1", item.ID, "blockers_unblocked"); len(got) != 0 {
		t.Fatalf("a delivered receipt replayed again: %q", got)
	}
}
