package codereview_test

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/codereview"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func testReviewKey(suffix string) assistantwire.CodeReviewKey {
	return assistantwire.CodeReviewKey{
		MachineID:  wireids.MachineID("m1"),
		RepoRoot:   "/repo",
		BaseSHA:    "base",
		HeadSHA:    "head-" + suffix,
		DiffDigest: "digest-" + suffix,
		Launcher:   "codex",
		Model:      "gpt-5",
		Effort:     "high",
	}
}

func TestSingleflightDedupAndExactlyOnceCleanup(t *testing.T) {
	sf := codereview.NewSingleflight()
	key := testReviewKey("1")

	fl1, w1, leader1 := sf.Acquire(key)
	fl2, w2, leader2 := sf.Acquire(key)
	if !leader1 || leader2 || fl1 != fl2 || w1 == w2 {
		t.Fatalf("Acquire dedup failed: leader=(%v,%v) same=%v waiters=(%d,%d)", leader1, leader2, fl1 == fl2, w1, w2)
	}

	info := assistantwire.CodeReviewStartInfo{
		MachineID:         wireids.MachineID("m1"),
		ReviewerSessionID: wireids.SessionID("rev-1"),
		Worktree:          "/tmp/wt-1",
		Launcher:          "codex",
		Model:             "gpt-5",
		CloseAction:       assistantwire.CodeReviewCloseSessionClose,
	}
	if _, clean := sf.PublishStart(fl1, info); clean {
		t.Fatalf("PublishStart must not claim cleanup while waiters are active")
	}
	if !sf.HasActiveWaiters("m1", "rev-1", "/tmp/wt-1") {
		t.Fatalf("expected HasActiveWaiters=true while flight is running")
	}
	if sf.ByReviewer("m1", "rev-1") != fl1 {
		t.Fatalf("ByReviewer did not find active flight")
	}

	// Complete concurrently from multiple goroutines; cleanup must be claimed exactly once.
	res := assistantwire.CodeReviewResult{Reply: "looks good", Outcome: assistantwire.AutoReviewOutcomeClean}
	var claims atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if c, ok := sf.Complete(fl1, res); ok {
				if c.CloseAction != assistantwire.CodeReviewCloseSessionClose || c.Worktree != "/tmp/wt-1" {
					t.Errorf("unexpected cleanup info: %+v", c)
				}
				claims.Add(1)
			}
		}()
	}
	wg.Wait()
	if claims.Load() != 1 {
		t.Fatalf("cleanup claims = %d, want exactly 1", claims.Load())
	}
	sf.MarkCleanupResult(fl1, true)
	if _, shouldClean, alreadyDone := sf.ClaimCleanup(fl1); shouldClean || !alreadyDone {
		t.Fatalf("ClaimCleanup after success = (%v, %v), want (false, true)", shouldClean, alreadyDone)
	}
	if fl2.Result().Reply != "looks good" || fl2.Result().Outcome != assistantwire.AutoReviewOutcomeClean {
		t.Fatalf("follower result mismatch: %+v", fl2.Result())
	}
	if sf.HasActiveWaiters("m1", "rev-1", "/tmp/wt-1") {
		t.Fatalf("expected HasActiveWaiters=false after completion")
	}
}

func TestSingleflightLeaderCancelHandsCleanupToFollower(t *testing.T) {
	sf := codereview.NewSingleflight()
	key := testReviewKey("handoff")

	fl, wLeader, isLeader := sf.Acquire(key)
	fl2, wFollower, isLeader2 := sf.Acquire(key)
	if !isLeader || isLeader2 || fl != fl2 {
		t.Fatalf("unexpected acquire result")
	}

	info := assistantwire.CodeReviewStartInfo{
		MachineID:         wireids.MachineID("m1"),
		ReviewerSessionID: wireids.SessionID("rev-stop"),
		Worktree:          "/tmp/wt-stop",
		CloseAction:       assistantwire.CodeReviewCloseSessionStop,
	}
	if _, clean := sf.PublishStart(fl, info); clean {
		t.Fatalf("unexpected cleanup on PublishStart")
	}

	// Leader cancels first: must NOT stop shared reviewer or remove worktree while follower is live.
	if _, clean := sf.ReleaseWaiter(fl, wLeader); clean {
		t.Fatalf("leader cancel must not claim cleanup while follower is active")
	}
	if !sf.HasActiveWaiters("m1", "rev-stop", "/tmp/wt-stop") {
		t.Fatalf("follower should still keep HasActiveWaiters=true")
	}
	if fl.IsDone() {
		t.Fatalf("flight must not close Done while follower is active")
	}

	// Follower cancels last: cleanup ownership safely transfers to follower with leader's CloseAction.
	cleanup, clean := sf.ReleaseWaiter(fl, wFollower)
	if !clean || cleanup.CloseAction != assistantwire.CodeReviewCloseSessionStop || cleanup.ReviewerSessionID != "rev-stop" {
		t.Fatalf("final waiter release = (%+v, %v), want session.stop cleanup", cleanup, clean)
	}
	if !fl.IsDone() {
		t.Fatalf("flight must be Done after final waiter leaves")
	}
}

func TestSingleflightAllCancelBeforePublishStartDefersCleanup(t *testing.T) {
	sf := codereview.NewSingleflight()
	key := testReviewKey("prestart-cancel")

	fl, w1, _ := sf.Acquire(key)
	_, w2, _ := sf.Acquire(key)

	if _, clean := sf.ReleaseWaiter(fl, w1); clean {
		t.Fatalf("unexpected cleanup while w2 still active")
	}
	if _, clean := sf.ReleaseWaiter(fl, w2); clean {
		t.Fatalf("cannot clean before PublishStart creates resources")
	}

	// A new flight for the same key acquired now must NOT be evicted by the old flight's PublishStart.
	flNew, wNew, isLeaderNew := sf.Acquire(key)
	if !isLeaderNew || flNew == fl {
		t.Fatalf("expected fresh flight after old flight evicted")
	}

	// Old leader finishes starting and calls PublishStart: must immediately claim cleanup for orphaned resources
	// and must not disturb flNew.
	orphan := assistantwire.CodeReviewStartInfo{
		MachineID:         wireids.MachineID("m1"),
		ReviewerSessionID: wireids.SessionID("rev-orphan"),
		Worktree:          "/tmp/wt-orphan",
		CloseAction:       assistantwire.CodeReviewCloseSessionClose,
	}
	cleanup, clean := sf.PublishStart(fl, orphan)
	if !clean || cleanup.ReviewerSessionID != "rev-orphan" {
		t.Fatalf("PublishStart after all waiters left = (%+v, %v), want orphan cleanup", cleanup, clean)
	}

	// Joining key must join flNew, proving fl's eviction did not touch flNew.
	flJoin, wJoin, isLeaderJoin := sf.Acquire(key)
	if isLeaderJoin || flJoin != flNew {
		t.Fatalf("old flight evicted new flight for same key")
	}
	sf.ReleaseWaiter(flNew, wNew)
	sf.ReleaseWaiter(flNew, wJoin)
}

func TestSingleflightTransientCleanupFailureIsRetryable(t *testing.T) {
	sf := codereview.NewSingleflight()
	key := testReviewKey("retry")
	fl, _, _ := sf.Acquire(key)
	sf.PublishStart(fl, assistantwire.CodeReviewStartInfo{
		MachineID:         wireids.MachineID("m1"),
		ReviewerSessionID: wireids.SessionID("rev-retry"),
		Worktree:          "/tmp/wt-retry",
		CloseAction:       assistantwire.CodeReviewCloseSessionStop,
	})
	cleanup, ok, found := sf.CompleteByReviewer("m1", "rev-retry", assistantwire.CodeReviewResult{Reply: "ok"})
	if !found || !ok || cleanup.CloseAction != assistantwire.CodeReviewCloseSessionStop {
		t.Fatalf("CompleteByReviewer = (%+v, %v, %v)", cleanup, ok, found)
	}
	// While cleanup is in flight, a concurrent tick must not double-claim.
	if _, retryOK, done := sf.ClaimCleanup(fl); retryOK || done {
		t.Fatalf("ClaimCleanup while claimed = (%v, %v), want (false, false)", retryOK, done)
	}
	// Transient stop failure releases the claim so the next tick retries cleanly.
	sf.MarkCleanupResult(fl, false)
	retryInfo, retryOK, done := sf.ClaimCleanup(fl)
	if !retryOK || done || retryInfo.Worktree != "/tmp/wt-retry" {
		t.Fatalf("ClaimCleanup after transient failure = (%+v, %v, %v)", retryInfo, retryOK, done)
	}
	sf.MarkCleanupResult(fl, true)
	if _, retryOK, done := sf.ClaimCleanup(fl); retryOK || !done {
		t.Fatalf("ClaimCleanup after final success = (%v, %v), want (false, true)", retryOK, done)
	}
}

func TestSingleflightLeaderStartFailureWakesFollowers(t *testing.T) {
	sf := codereview.NewSingleflight()
	key := testReviewKey("fail")
	fl, _, _ := sf.Acquire(key)
	fl2, _, isLeader2 := sf.Acquire(key)
	if isLeader2 || fl2 != fl {
		t.Fatalf("follower did not join")
	}
	cleanup, clean := sf.PublishStart(fl, assistantwire.CodeReviewStartInfo{
		MachineID:   wireids.MachineID("m1"),
		Worktree:    "/tmp/wt-partial",
		FailureText: "start failed",
		Outcome:     assistantwire.AutoReviewOutcomeFailed,
	})
	if !clean || cleanup.Worktree != "/tmp/wt-partial" {
		t.Fatalf("partial snapshot on start failure was not claimed for cleanup: %+v, %v", cleanup, clean)
	}
	<-fl2.Started()
	<-fl2.Done()
	if fl2.Result().FailureText != "start failed" || fl2.Result().Outcome != assistantwire.AutoReviewOutcomeFailed {
		t.Fatalf("follower did not observe start failure: %+v", fl2.Result())
	}
}

func TestSingleflightWorktreeCleanupBeforeAndAfterComplete(t *testing.T) {
	sf := codereview.NewSingleflight()
	fl, _, _ := sf.Acquire(testReviewKey("wt-early"))
	if _, clean := sf.SetWorktree(fl, wireids.MachineID("m1"), "/tmp/wt-early", assistantwire.CodeReviewCloseSessionClose); clean {
		t.Fatal("SetWorktree must not claim cleanup while flight is active")
	}
	info, clean := sf.Complete(fl, assistantwire.CodeReviewResult{FailureText: "tree shared"})
	if !clean || info.Worktree != "/tmp/wt-early" {
		t.Fatalf("Complete did not claim registered worktree: (%+v, %v)", info, clean)
	}
	sf.MarkCleanupResult(fl, true)
	if _, clean2 := sf.PublishStart(fl, assistantwire.CodeReviewStartInfo{MachineID: wireids.MachineID("m1"), Worktree: "/tmp/wt-early", FailureText: "late"}); clean2 {
		t.Fatal("PublishStart double-cleaned worktree already cleaned by Complete")
	}

	fl2, _, _ := sf.Acquire(testReviewKey("wt-late"))
	if _, clean := sf.Complete(fl2, assistantwire.CodeReviewResult{Cancelled: "cancelled"}); clean {
		t.Fatal("Complete with no resources should not claim cleanup")
	}
	info2, clean2 := sf.SetWorktree(fl2, wireids.MachineID("m1"), "/tmp/wt-late", assistantwire.CodeReviewCloseSessionClose)
	if !clean2 || info2.Worktree != "/tmp/wt-late" {
		t.Fatalf("SetWorktree after Complete did not claim orphan worktree: (%+v, %v)", info2, clean2)
	}
}

func TestSingleflightLatePublishStartCleansDeltaSessionAndPreservesSetWorktree(t *testing.T) {
	sf := codereview.NewSingleflight()
	// Case 1: Complete cleaned worktree first (cleanupDone=true); late PublishStart brings a brand-new reviewer session.
	fl, _, _ := sf.Acquire(testReviewKey("late-session-done"))
	sf.SetWorktree(fl, wireids.MachineID("m1"), "/tmp/wt-1", assistantwire.CodeReviewCloseSessionClose)
	info, clean := sf.Complete(fl, assistantwire.CodeReviewResult{Cancelled: "cancelled"})
	if !clean || info.Worktree != "/tmp/wt-1" {
		t.Fatalf("Complete = (%+v, %v)", info, clean)
	}
	sf.MarkCleanupResult(fl, true)

	delta, cleanDelta := sf.PublishStart(fl, assistantwire.CodeReviewStartInfo{
		MachineID:         wireids.MachineID("m1"),
		ReviewerSessionID: wireids.SessionID("rev-orphan"),
		Worktree:          "/tmp/wt-1",
		CloseAction:       assistantwire.CodeReviewCloseSessionClose,
	})
	if !cleanDelta || delta.ReviewerSessionID != "rev-orphan" || delta.Worktree != "" {
		t.Fatalf("expected delta cleanup for new session only (no duplicate worktree), got (%+v, %v)", delta, cleanDelta)
	}
	sf.MarkCleanupResult(fl, true)

	// Case 2: Primary worktree cleanup is still in flight (cleanupClaimed=true, cleanupDone=false); late PublishStart
	// brings a new session. Delta cleanup completion must not prematurely mark primary cleanup as done.
	fl2, _, _ := sf.Acquire(testReviewKey("late-session-inflight"))
	sf.SetWorktree(fl2, wireids.MachineID("m1"), "/tmp/wt-2", assistantwire.CodeReviewCloseSessionStop)
	if _, ok := sf.Complete(fl2, assistantwire.CodeReviewResult{Cancelled: "cancelled"}); !ok {
		t.Fatal("expected primary cleanup claim")
	}
	delta2, cleanDelta2 := sf.PublishStart(fl2, assistantwire.CodeReviewStartInfo{
		MachineID:         wireids.MachineID("m1"),
		ReviewerSessionID: wireids.SessionID("rev-inflight"),
		Worktree:          "/tmp/wt-2",
		CloseAction:       assistantwire.CodeReviewCloseSessionStop,
	})
	if !cleanDelta2 || delta2.ReviewerSessionID != "rev-inflight" || delta2.Worktree != "" {
		t.Fatalf("expected in-flight delta cleanup, got (%+v, %v)", delta2, cleanDelta2)
	}
	sf.MarkCleanupResult(fl2, true)  // delta finishes first
	sf.MarkCleanupResult(fl2, false) // primary worktree cleanup fails transiently -> must remain retryable
	if retry, ok, done := sf.ClaimCleanup(fl2); !ok || done || retry.Worktree != "/tmp/wt-2" {
		t.Fatalf("primary cleanup lost retryability after delta finished: (%+v, %v, %v)", retry, ok, done)
	}

	// Case 3: !startedOnce PublishStart with empty Worktree (e.g. panic defer) preserves SetWorktree metadata.
	fl3, _, _ := sf.Acquire(testReviewKey("panic-defer"))
	sf.SetWorktree(fl3, wireids.MachineID("m1"), "/tmp/wt-panic", assistantwire.CodeReviewCloseSessionClose)
	cleanup3, clean3 := sf.PublishStart(fl3, assistantwire.CodeReviewStartInfo{
		MachineID:   wireids.MachineID("m1"),
		FailureText: "panic aborted",
		Outcome:     assistantwire.AutoReviewOutcomeFailed,
	})
	if !clean3 || cleanup3.Worktree != "/tmp/wt-panic" {
		t.Fatalf("PublishStart wiped SetWorktree on failStart: (%+v, %v)", cleanup3, clean3)
	}

	// Case 4: Both (false, true) failure/success interleavings across concurrent primary & delta cleanups keep
	// cleanupDone=false and leave full fl.startInfo retryable once both drain.
	for _, tc := range []struct {
		name         string
		first, secnd bool
	}{
		{"primary_fails_first_then_delta_succeeds", false, true},
		{"delta_succeeds_first_then_primary_fails", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fl4, _, _ := sf.Acquire(testReviewKey("interleave-" + tc.name))
			sf.SetWorktree(fl4, wireids.MachineID("m1"), "/tmp/wt-il", assistantwire.CodeReviewCloseSessionClose)
			if _, ok := sf.Complete(fl4, assistantwire.CodeReviewResult{Cancelled: "cancelled"}); !ok {
				t.Fatal("expected primary claim")
			}
			if d, ok := sf.PublishStart(fl4, assistantwire.CodeReviewStartInfo{
				MachineID: wireids.MachineID("m1"), ReviewerSessionID: wireids.SessionID("rev-il"),
				Worktree: "/tmp/wt-il", CloseAction: assistantwire.CodeReviewCloseSessionClose,
			}); !ok || d.ReviewerSessionID != "rev-il" || d.Worktree != "" {
				t.Fatalf("expected delta claim, got (%+v, %v)", d, ok)
			}
			sf.MarkCleanupResult(fl4, tc.first)
			if _, retryNow, doneNow := sf.ClaimCleanup(fl4); retryNow || doneNow {
				t.Fatalf("ClaimCleanup while second cleanup still in flight = (%v, %v)", retryNow, doneNow)
			}
			sf.MarkCleanupResult(fl4, tc.secnd)
			if fl4.IsCleanupDone() {
				t.Fatal("sticky failure must prevent cleanupDone=true")
			}
			retry, ok, done := sf.ClaimCleanup(fl4)
			if !ok || done || retry.Worktree != "/tmp/wt-il" || retry.ReviewerSessionID != "rev-il" {
				t.Fatalf("expected full retry after sticky failure, got (%+v, %v, %v)", retry, ok, done)
			}
			sf.MarkCleanupResult(fl4, true)
			if !fl4.IsCleanupDone() {
				t.Fatal("expected cleanupDone=true after retry succeeds")
			}
		})
	}
}

func TestSingleflightSetWorktreeAfterClaimCleanupClaimsOrphanWorktree(t *testing.T) {
	sf := codereview.NewSingleflight()

	// Case 1: Complete runs before worktree.snapshot returns; a cleanup tick calls ClaimCleanup
	// while startInfo still has no physical resources (marking cleanupDone=true); then SetWorktree
	// arrives with the newly created worktree. SetWorktree must re-open cleanup and claim it once.
	fl, _, _ := sf.Acquire(testReviewKey("wt-after-claim-done"))
	if _, clean := sf.Complete(fl, assistantwire.CodeReviewResult{Cancelled: "cancelled"}); clean {
		t.Fatal("Complete with no resources should not claim cleanup")
	}
	if _, shouldClean, alreadyDone := sf.ClaimCleanup(fl); shouldClean || !alreadyDone {
		t.Fatalf("ClaimCleanup with no resources = (%v, %v), want (false, true)", shouldClean, alreadyDone)
	}
	if !fl.IsCleanupDone() {
		t.Fatal("expected cleanupDone=true after empty ClaimCleanup")
	}

	cleanup, clean := sf.SetWorktree(fl, wireids.MachineID("m1"), "/tmp/wt-late-after-done", assistantwire.CodeReviewCloseSessionClose)
	if !clean || cleanup.Worktree != "/tmp/wt-late-after-done" || cleanup.MachineID != "m1" || cleanup.CloseAction != assistantwire.CodeReviewCloseSessionClose {
		t.Fatalf("SetWorktree after ClaimCleanup = (%+v, %v), want orphan worktree cleanup", cleanup, clean)
	}
	if fl.IsCleanupDone() {
		t.Fatal("IsCleanupDone must be false while late SetWorktree cleanup is in flight")
	}

	// Transient failure during late worktree cleanup must leave it retryable via ClaimCleanup.
	sf.MarkCleanupResult(fl, false)
	if fl.IsCleanupDone() {
		t.Fatal("IsCleanupDone must stay false after failed late worktree cleanup")
	}
	retry, retryOK, retryDone := sf.ClaimCleanup(fl)
	if !retryOK || retryDone || retry.Worktree != "/tmp/wt-late-after-done" {
		t.Fatalf("ClaimCleanup after failed late SetWorktree cleanup = (%+v, %v, %v)", retry, retryOK, retryDone)
	}
	sf.MarkCleanupResult(fl, true)
	if !fl.IsCleanupDone() {
		t.Fatal("expected IsCleanupDone=true after retry succeeds")
	}

	// Subsequent PublishStart from failStart carrying the same worktree must not double-clean.
	if dup, dupClean := sf.PublishStart(fl, assistantwire.CodeReviewStartInfo{
		MachineID:   wireids.MachineID("m1"),
		Worktree:    "/tmp/wt-late-after-done",
		FailureText: "cancelled",
		CloseAction: assistantwire.CodeReviewCloseSessionClose,
	}); dupClean {
		t.Fatalf("PublishStart double-cleaned worktree already cleaned by SetWorktree: %+v", dup)
	}

	// Case 2: Late SetWorktree arriving while another cleanup is already in flight must claim delta
	// cleanup for the worktree and preserve sticky failure semantics until both cleanups finish.
	fl2, _, _ := sf.Acquire(testReviewKey("wt-while-inflight"))
	if _, clean := sf.PublishStart(fl2, assistantwire.CodeReviewStartInfo{
		MachineID:         wireids.MachineID("m1"),
		ReviewerSessionID: wireids.SessionID("rev-only"),
		CloseAction:       assistantwire.CodeReviewCloseSessionStop,
	}); clean {
		t.Fatal("PublishStart must not claim cleanup while waiter is active")
	}
	if _, clean := sf.Complete(fl2, assistantwire.CodeReviewResult{Cancelled: "cancelled"}); !clean {
		t.Fatal("expected primary session cleanup claim")
	}
	delta, deltaClean := sf.SetWorktree(fl2, wireids.MachineID("m1"), "/tmp/wt-delta", assistantwire.CodeReviewCloseSessionStop)
	if !deltaClean || delta.Worktree != "/tmp/wt-delta" || delta.ReviewerSessionID != "" {
		t.Fatalf("SetWorktree while cleanup in flight = (%+v, %v), want worktree-only delta", delta, deltaClean)
	}
	sf.MarkCleanupResult(fl2, true)
	if fl2.IsCleanupDone() {
		t.Fatal("IsCleanupDone must stay false while second cleanup is still in flight")
	}
	sf.MarkCleanupResult(fl2, false)
	if fl2.IsCleanupDone() {
		t.Fatal("sticky failure must keep IsCleanupDone=false")
	}
	retry2, ok2, done2 := sf.ClaimCleanup(fl2)
	if !ok2 || done2 || retry2.Worktree != "/tmp/wt-delta" || retry2.ReviewerSessionID != "rev-only" {
		t.Fatalf("expected full retry after sticky failure, got (%+v, %v, %v)", retry2, ok2, done2)
	}
	sf.MarkCleanupResult(fl2, true)
	if !fl2.IsCleanupDone() {
		t.Fatal("expected cleanupDone=true after retry succeeds")
	}
}
