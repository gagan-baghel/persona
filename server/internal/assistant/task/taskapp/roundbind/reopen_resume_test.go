package roundbind

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

func TestEffectiveReopenedWork(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	reopen := t0.Add(time.Minute)
	doneAt := reopen.Add(30 * time.Second)
	resumed := reopen.Add(15 * time.Second)

	// Already worked after reopen: kept verbatim.
	if w, ok := EffectiveReopenedWork(&reopen, doneAt, true, &resumed, "done", doneAt); !ok || !w.Equal(doneAt) {
		t.Fatalf("worked after reopen = (%v, %v)", w, ok)
	}
	// Missing in-memory work after restart: uses post-reopen done report first.
	if w, ok := EffectiveReopenedWork(&reopen, time.Time{}, false, &resumed, "done", doneAt); !ok || !w.Equal(doneAt) {
		t.Fatalf("post-reopen done report = (%v, %v), want %v", w, ok, doneAt)
	}
	// No done report yet: falls back to post-reopen resumed_at.
	if w, ok := EffectiveReopenedWork(&reopen, t0, true, &resumed, "", time.Time{}); !ok || !w.Equal(resumed) {
		t.Fatalf("post-reopen resumed_at = (%v, %v), want %v", w, ok, resumed)
	}
	// Nothing after reopen: unchanged.
	if w, ok := EffectiveReopenedWork(&reopen, t0, true, &t0, "done", t0); !ok || !w.Equal(t0) {
		t.Fatalf("pre-reopen markers should not override = (%v, %v)", w, ok)
	}
}

func TestIsStandaloneCompactionRowAndHasActiveWorkingRow(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	fin := now.Add(2 * time.Second)
	running := &proto.Compaction{State: proto.CompactionRunning, StartedAt: now}
	done := &proto.Compaction{State: proto.CompactionDone, StartedAt: now, FinishedAt: &fin}

	if !IsStandaloneCompactionRow(running, proto.StatusWorking, now) {
		t.Fatal("CompactionRunning row must be standalone compaction")
	}
	if !IsStandaloneCompactionRow(done, proto.StatusWorking, fin) {
		t.Fatal("lagging working poll at CompactionDone FinishedAt must be standalone compaction")
	}
	if IsStandaloneCompactionRow(done, proto.StatusWorking, fin.Add(time.Second)) {
		t.Fatal("working poll after CompactionDone FinishedAt must not be standalone compaction")
	}
	if IsStandaloneCompactionRow(nil, proto.StatusWorking, now) {
		t.Fatal("plain working row without Compaction flag must not be standalone compaction")
	}

	if HasActiveWorkingRow([]proto.Session{
		{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Compaction: running, UpdatedAt: now},
		{SessionID: "s2", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now},
	}) {
		t.Fatal("standalone compaction + idle rows must not report active working")
	}
	if !HasActiveWorkingRow([]proto.Session{
		{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now},
	}) {
		t.Fatal("non-compaction working row must report active working")
	}
	for _, tc := range []struct {
		name string
		row  proto.Session
	}{
		{name: "blocked", row: proto.Session{SessionID: "s1", Status: proto.StatusBlocked, UpdatedAt: now}},
		{name: "needs_you", row: proto.Session{SessionID: "s1", Status: proto.StatusIdle, State: proto.StateNeedsYou, UpdatedAt: now}},
		{name: "pending_interactions", row: proto.Session{SessionID: "s1", Status: proto.StatusIdle, PendingInteractions: 1, UpdatedAt: now}},
		{name: "starting", row: proto.Session{SessionID: "s1", Status: proto.StatusIdle, Starting: true, UpdatedAt: now}},
		{name: "work_blocked_interaction", row: proto.Session{SessionID: "s1", Status: proto.StatusIdle, Work: &proto.WorkState{Phase: proto.WorkBlocked, InteractionID: "ix-1"}, UpdatedAt: now}},
	} {
		if !HasActiveWorkingRow([]proto.Session{tc.row}) {
			t.Fatalf("%s row must report active running", tc.name)
		}
	}
}

func TestIsIdleCompactionListEdge(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	cAt := t0.Add(time.Minute)
	closedAndCompacted := []proto.Item{
		{ID: "u1", Role: "user", Kind: proto.KindText, Text: "fix", TS: t0.Add(-time.Second)},
		{ID: "d1", Role: "system", Kind: "turn_duration", TS: t0},
		{ID: "cb1", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}, TS: cAt},
		{ID: "cs1", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactSummaryNotice, TS: cAt.Add(100 * time.Millisecond)},
	}

	if key, ok := IsIdleCompactionListEdge(closedAndCompacted, cAt.Add(500*time.Millisecond), true, "d1"); !ok || key != "d1" {
		t.Fatalf("recent compaction tail matching ledger turn key = (%q, %v), want (d1, true)", key, ok)
	}
	// Hours-old compaction must NOT match a later real prompt even when turnKey matches.
	if _, ok := IsIdleCompactionListEdge(closedAndCompacted, cAt.Add(2*time.Hour), true, "d1"); ok {
		t.Fatal("hours-old compaction must not suppress a later working list edge")
	}
	// Zero row timestamp must not match.
	if _, ok := IsIdleCompactionListEdge(closedAndCompacted, time.Time{}, true, "d1"); ok {
		t.Fatal("zero row timestamp must not match")
	}
	// Mismatched ledger turn key must not match.
	if _, ok := IsIdleCompactionListEdge(closedAndCompacted, cAt.Add(500*time.Millisecond), true, "d2"); ok {
		t.Fatal("mismatched turn key must not match")
	}
	// Real prompt appended after compaction must not match.
	withPrompt := append(append([]proto.Item(nil), closedAndCompacted...),
		proto.Item{ID: "u2", Role: "user", Kind: proto.KindText, Text: "real work", TS: cAt.Add(time.Second)},
	)
	if _, ok := IsIdleCompactionListEdge(withPrompt, cAt.Add(time.Second), true, "d1"); ok {
		t.Fatal("open user prompt after compaction must not match")
	}
}

func TestClassifyAndConfirmUnconfirmedIdle(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	openItems := []proto.Item{{ID: "u3", Role: "user", Kind: proto.KindText, Text: "new prompt", TS: now}}
	if got := ClassifyUnconfirmedEnd("turn-2", "turn-2", false, false, true, openItems); got != UnconfirmedStillOpen {
		t.Fatalf("open turn = %d, want UnconfirmedStillOpen", got)
	}
	if got := ClassifyUnconfirmedEnd("turn-2", "turn-3", true, false, false, nil); got != UnconfirmedRealTurn {
		t.Fatalf("new closed turn = %d, want UnconfirmedRealTurn", got)
	}
	if got := ClassifyUnconfirmedEnd("turn-2", "turn-2", true, false, true, nil); got != UnconfirmedIdleCompaction {
		t.Fatalf("same closed turn = %d, want UnconfirmedIdleCompaction", got)
	}

	idleRow := proto.Session{SessionID: "s1", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now}
	// Unreachable agent fails closed.
	cleared := false
	if ConfirmUnconfirmedIdle("turn-2", false, true, []proto.Session{idleRow}, nil, nil, nil, func() { cleared = true }) || cleared {
		t.Fatal("unreachable agent must fail closed")
	}
	// New closed turn invokes onNewTurn and fails closed.
	settledNew := false
	if ConfirmUnconfirmedIdle("turn-2", true, true, []proto.Session{idleRow}, nil,
		func(proto.Session) (string, bool, bool, bool, bool, bool, []proto.Item) {
			return "turn-3", true, false, false, false, true, nil
		},
		func(proto.Session) { settledNew = true }, func() { cleared = true }) || !settledNew || cleared {
		t.Fatalf("new closed turn: settledNew=%v cleared=%v", settledNew, cleared)
	}
	// Same closed turn with no open items confirms idle and clears mark.
	if !ConfirmUnconfirmedIdle("turn-2", true, true, []proto.Session{idleRow}, nil,
		func(proto.Session) (string, bool, bool, bool, bool, bool, []proto.Item) {
			return "turn-2", true, false, true, false, true, nil
		},
		nil, func() { cleared = true }) || !cleared {
		t.Fatalf("genuine idle compaction: cleared=%v", cleared)
	}
}

func TestCanReconcileStoppedResumedAndLastSendAfterReview(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	resumed := t0.Add(time.Minute)
	doneAt := resumed.Add(10 * time.Second)
	sendBefore := t0.Add(30 * time.Second)
	sendAfter := doneAt.Add(5 * time.Second)
	turnEndedAfterSend := sendAfter.Add(10 * time.Second)

	// Send before resumed_at + done report after resumed_at: allowed (production RV9 shape).
	if !CanReconcileStoppedResumed(&resumed, true, "done", doneAt, sendBefore, t0, false) {
		t.Fatal("send before resumed_at must not block reconciliation")
	}
	// Delivered send AFTER resumed_at with no subsequent turn end: refused (M1c / RV5d), even if checkCoversResumed.
	if CanReconcileStoppedResumed(&resumed, true, "done", doneAt, sendAfter, t0, true) {
		t.Fatal("delivered send after resumed_at must keep refusal until next turn ends")
	}
	// Once a turn ends after that send: allowed again.
	if !CanReconcileStoppedResumed(&resumed, true, "done", doneAt, sendAfter, turnEndedAfterSend, false) {
		t.Fatal("turn end after delivered send must lift send hold")
	}
	// No done report and start was heard without covering check: refused.
	if CanReconcileStoppedResumed(&resumed, true, "", time.Time{}, time.Time{}, t0, false) {
		t.Fatal("heard start without done report or covering check must stay refused")
	}
	// Heard start with persisted check.verdict=done covering resumed_at: allowed.
	if !CanReconcileStoppedResumed(&resumed, true, "done", t0, sendBefore, t0, true) {
		t.Fatal("covering done check must allow reconciliation even with heard start and older done report")
	}
	// Unheard start with no post-resumed send: allowed.
	if !CanReconcileStoppedResumed(&resumed, false, "", time.Time{}, sendBefore, t0, false) {
		t.Fatal("unheard start without post-resumed send should allow reconciliation")
	}
	// CheckCoversResumed verifies verdict=="done" (or verdict=="not_done" once delivery merged) and both checkAt & workSince >= resumedAt.
	if !CheckCoversResumed(&resumed, "done", doneAt, resumed) {
		t.Fatal("CheckCoversResumed must accept done check covering resumed_at")
	}
	if !CheckCoversResumed(&resumed, "not_done", doneAt, resumed, true) {
		t.Fatal("CheckCoversResumed must accept not_done check covering resumed_at once delivery merged")
	}
	if CheckCoversResumed(&resumed, "done", doneAt, t0) || CheckCoversResumed(&resumed, "not_done", doneAt, resumed) || CheckCoversResumed(&resumed, "unsure", doneAt, resumed, true) {
		t.Fatal("CheckCoversResumed must reject pre-resumed work_since, unmerged not_done, or unsure verdict")
	}

	// LastSendAfterReview excludes FollowedUpAt equal to or older than the latest review.
	reviewAt := t0.Add(2 * time.Minute)
	if got := LastSendAfterReview(&reviewAt, reviewAt); !got.IsZero() {
		t.Fatalf("FollowedUpAt from review should be ignored, got %v", got)
	}
	afterRev := reviewAt.Add(time.Second)
	if got := LastSendAfterReview(&afterRev, reviewAt, sendBefore); !got.Equal(afterRev) {
		t.Fatalf("LastSendAfterReview = %v, want %v", got, afterRev)
	}
}

func TestShouldFinishOpenForAccept(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	if !ShouldFinishOpenForAccept(true, false, nil) {
		t.Fatal("empty transcript in forAccept mode may reconcile")
	}
	if ShouldFinishOpenForAccept(false, false, nil) {
		t.Fatal("non-forAccept mode must not finish")
	}
	if ShouldFinishOpenForAccept(true, true, nil) {
		t.Fatal("awaitingAnswer must stay refused")
	}
	openItems := []proto.Item{
		{ID: "d1", Role: "system", Kind: "turn_duration", TS: now.Add(-time.Second)},
		{ID: "u2", Role: "user", Kind: proto.KindText, Text: "Redo iPad layout", TS: now},
	}
	if ShouldFinishOpenForAccept(true, false, openItems) {
		t.Fatal("open transcript turn must keep accept refused (M1b)")
	}
}

func TestDecideRecoveredTurn(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Minute)

	cases := []struct {
		name string
		got  int
		want int
	}{
		{
			name: "interrupted_without_done_report_keeps_durable_recovered",
			got:  DecideRecoveredTurn(false, true, false, false, false, time.Time{}, "", true, t0, "", time.Time{}, true),
			want: StoppedResumedKeepRecovered,
		},
		{
			name: "interrupted_with_later_done_report_auto_finishes",
			got:  DecideRecoveredTurn(false, true, false, false, false, time.Time{}, "", true, t0, "done", t1, true),
			want: StoppedResumedAutoFinish,
		},
		{
			name: "non_done_non_interrupted_clears",
			got:  DecideRecoveredTurn(false, false, false, false, false, time.Time{}, "", true, t0, "", time.Time{}, true),
			want: StoppedResumedClear,
		},
		{
			name: "deferred_action_waits",
			got:  DecideRecoveredTurn(true, false, true, false, true, t0, "", true, t0, "", time.Time{}, true),
			want: StoppedResumedWait,
		},
		{
			name: "judge_failures_wait",
			got:  DecideRecoveredTurn(true, false, false, true, false, time.Time{}, "", true, t0, "", time.Time{}, true),
			want: StoppedResumedWait,
		},
		{
			name: "unjudged_done_turn_resumes",
			got:  DecideRecoveredTurn(true, false, false, false, false, time.Time{}, "", true, t0, "", time.Time{}, true),
			want: StoppedResumedResume,
		},
		{
			name: "judged_with_skip_rejudges",
			got:  DecideRecoveredTurn(true, false, false, false, true, t0, "reopened", true, t0, "", time.Time{}, true),
			want: StoppedResumedRejudge,
		},
		{
			name: "judged_with_newer_done_report_rejudges",
			got:  DecideRecoveredTurn(true, false, false, false, true, t0, "", true, t0, "done", t1, true),
			want: StoppedResumedRejudge,
		},
		{
			name: "judged_current_clears",
			got:  DecideRecoveredTurn(true, false, false, false, true, t1, "", true, t0, "done", t0, true),
			want: StoppedResumedClear,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Fatalf("got %d, want %d", tc.got, tc.want)
			}
		})
	}
}

func TestBriefCompletionRound(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	prev := t0.Add(time.Minute)
	resumed := prev.Add(30 * time.Second)

	id, start, skip := BriefCompletionRound("r1", t0, nil, "report_to_supervisor", nil)
	if skip || id != "r1" || !start.Equal(t0) {
		t.Fatalf("first completion = (%q, %v, %v)", id, start, skip)
	}
	id, start, skip = BriefCompletionRound("r1", t0, &prev, "report_to_supervisor", &resumed)
	if skip || id == "r1" || !start.Equal(resumed) {
		t.Fatalf("resumed completion = (%q, %v, %v)", id, start, skip)
	}
	if _, _, skip = BriefCompletionRound("r1", t0, &prev, "report_to_supervisor", &prev); !skip {
		t.Fatal("same-round duplicate report must be skipped")
	}
	if _, _, skip = BriefCompletionRound("r1", t0, &prev, "task_review", &resumed); !skip {
		t.Fatal("non-report source on already-completed round must be skipped")
	}
	// Unconfirmed suppressed real round with report_to_supervisor(done) after prev records a new completion.
	id, start, skip = BriefCompletionRoundLazy("r1", t0, &prev, "report_to_supervisor", nil, func() bool { return true }, resumed)
	if skip || id == "r1" || !start.Equal(resumed) {
		t.Fatalf("unconfirmed suppressed round report = (%q, %v, %v)", id, start, skip)
	}
	if _, _, skip = BriefCompletionRoundLazy("r1", t0, &prev, "report_to_supervisor", nil, func() bool { return false }, resumed); !skip {
		t.Fatal("non-unconfirmed report without resumed_at must still be skipped")
	}
}

func TestDeferUnconfirmedListStartAndWatchRetryBackoff(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	compactItems := []proto.Item{
		{ID: "t1", Role: "system", Kind: "turn_duration", TS: t0.Add(-10 * time.Second), TurnDuration: &proto.TurnDuration{TurnID: "turn-1"}},
		{ID: "cb", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}, TS: t0},
	}
	realItems := []proto.Item{
		{ID: "u2", Role: "user", Kind: proto.KindText, Text: "Do more work", TS: t0},
	}

	// Off-queue confirmed idle compaction: no synchronous read on caller, persists seed then confirms tailKey.
	var seeded, confirmed string
	var rg RecoverGate
	var jg Judging
	readStarted, releaseRead := make(chan struct{}), make(chan struct{})
	deferred := DeferUnconfirmedListStart(true, true, func() bool { return false },
		func() (bool, bool, bool, bool, string, string, time.Time) {
			return true, true, true, false, "turn-1", "done", t0
		},
		true, t0.Add(time.Second), t0,
		func(k string) { seeded = k },
		&rg, &jg, context.Background(),
		func(context.Context) ([]proto.Item, bool) {
			close(readStarted)
			<-releaseRead
			return compactItems, true
		},
		func(fn func()) { fn() },
		func(context.Context) (bool, bool, bool, string, string, time.Time) {
			return true, true, true, "turn-1", "done", t0
		},
		func(_ context.Context, k string) { confirmed = k },
		func() (bool, bool, string, time.Time) {
			t.Fatal("must not start real work for idle compaction")
			return false, false, "", time.Time{}
		},
		nil, nil, func(context.Context) { t.Fatal("must not call startWork for idle compaction") })
	if !deferred || seeded != "turn-1" {
		t.Fatalf("deferred=%v seeded=%q", deferred, seeded)
	}
	<-readStarted
	close(releaseRead)
	jg.Wait()
	rg.Wait()
	if confirmed != "turn-1" {
		t.Fatalf("confirmed tailKey = %q, want turn-1", confirmed)
	}

	// Prompt sent after settled or unjudged turn with !shouldCheck skips deferral immediately.
	if DeferUnconfirmedListStart(true, true, func() bool { return false },
		func() (bool, bool, bool, bool, string, string, time.Time) {
			return false, false, false, true, "", "", time.Time{}
		},
		true, t0.Add(time.Second), t0, func(string) { t.Fatal("must not mark when prompt sent after settled") },
		&rg, &jg, context.Background(), nil, nil, nil, nil, nil, nil, nil, nil) {
		t.Fatal("prompt sent after settled must not defer")
	}
	if DeferUnconfirmedListStart(true, true, func() bool { return false },
		func() (bool, bool, bool, bool, string, string, time.Time) {
			return true, true, false, false, "turn-1", "done", t0
		},
		false, t0.Add(time.Second), t0, func(string) { t.Fatal("must not mark for unjudged turn without review/done state") },
		&rg, &jg, context.Background(), nil, nil, nil, nil, nil, nil, nil, nil) {
		t.Fatal("unjudged turn without review/done state must not defer")
	}
	if !PromptSentAfterSettled(t0.Add(time.Second), t0) || PromptSentAfterSettled(t0, t0.Add(time.Second)) || PromptSentAfterSettled(time.Time{}, t0) {
		t.Fatal("PromptSentAfterSettled boundary check failed")
	}

	// Off-queue real start: preserves newer settle timer and newer done report while starting work.
	var rg2 RecoverGate
	var jg2 Judging
	canceledTimer, clearedDone, startedWork := false, false, false
	DeferUnconfirmedListStart(true, true, func() bool { return false },
		func() (bool, bool, bool, bool, string, string, time.Time) {
			return true, true, true, false, "turn-1", "done", t0
		},
		true, t0.Add(time.Second), t0,
		func(string) {}, &rg2, &jg2, context.Background(),
		func(context.Context) ([]proto.Item, bool) { return realItems, true },
		func(fn func()) { fn() },
		func(context.Context) (bool, bool, bool, string, string, time.Time) {
			return true, true, true, "turn-1", "done", t0
		},
		func(context.Context, string) { t.Fatal("must not confirm real prompt as idle compaction") },
		func() (bool, bool, string, time.Time) { return false, true, "done", t0.Add(time.Second) },
		func() { canceledTimer = true }, func(context.Context) { clearedDone = true }, func(context.Context) { startedWork = true })
	jg2.Wait()
	rg2.Wait()
	if canceledTimer || clearedDone || !startedWork {
		t.Fatalf("real start flags: canceledTimer=%v clearedDone=%v startedWork=%v", canceledTimer, clearedDone, startedWork)
	}

	// Stop gate: stopping while off-queue read is in flight cancels pctx and writes nothing (marker stays).
	var rgStop RecoverGate
	var jgStop Judging
	stopEntered, stopCtxDone := make(chan struct{}), make(chan struct{})
	DeferUnconfirmedListStart(true, true, func() bool { return false },
		func() (bool, bool, bool, bool, string, string, time.Time) {
			return true, true, true, false, "turn-1", "done", t0
		},
		true, t0.Add(time.Second), t0,
		func(string) {}, &rgStop, &jgStop, context.Background(),
		func(pctx context.Context) ([]proto.Item, bool) {
			close(stopEntered)
			<-pctx.Done()
			close(stopCtxDone)
			return realItems, true // even if read returns data after Stop, nothing may land
		},
		func(fn func()) { fn() },
		func(context.Context) (bool, bool, bool, string, string, time.Time) {
			t.Fatal("must not readCurrent or land after Stop")
			return false, false, false, "", "", time.Time{}
		},
		func(context.Context, string) { t.Fatal("must not confirm after Stop") },
		nil, nil, nil, func(context.Context) { t.Fatal("must not startWork after Stop") })
	<-stopEntered
	jgStop.Stop()
	<-stopCtxDone
	jgStop.Wait()
	rgStop.Wait()

	// F7 anchor-shift recheck: a real start whose first check sees an updated ledger anchor rechecks once and lands.
	var rgRecheck RecoverGate
	var jgRecheck Judging
	reads, checks, landed := 0, 0, false
	DeferUnconfirmedListStart(true, true, func() bool { return false },
		func() (bool, bool, bool, bool, string, string, time.Time) {
			return false, false, false, false, "", "", time.Time{}
		},
		true, t0.Add(time.Second), t0,
		func(string) {}, &rgRecheck, &jgRecheck, context.Background(),
		func(context.Context) ([]proto.Item, bool) { reads++; return realItems, true },
		func(fn func()) { fn() },
		func(context.Context) (bool, bool, bool, string, string, time.Time) {
			checks++
			return true, true, true, "turn-prev", "done", t0
		},
		func(context.Context, string) { t.Fatal("must not confirm real start as compaction") },
		func() (bool, bool, string, time.Time) { return false, false, "", time.Time{} },
		nil, nil, func(context.Context) { landed = true })
	jgRecheck.Wait()
	rgRecheck.Wait()
	if reads != 2 || checks != 2 || !landed {
		t.Fatalf("anchor-shift recheck: reads=%d checks=%d landed=%v", reads, checks, landed)
	}

	// WatchNeedsResumedOrUnconfirmed respects retryHold even when an unconfirmed mark is present,
	// and handles both unconfirmed markers and restarted first rounds (hasResumed from RoundResumed).
	if WatchNeedsResumedOrUnconfirmed(true, true, false, true, false, false, true, false, false, false) {
		t.Fatal("retryHold must suppress watchTurn backoff even while unconfirmed mark is present")
	}
	if !WatchNeedsResumedOrUnconfirmed(true, true, false, true, false, false, false, false, false, false) {
		t.Fatal("unconfirmed mark without retryHold must trigger watchTurn")
	}
	if !WatchNeedsResumedOrUnconfirmed(true, true, false, false, true, false, false, false, false, false) {
		t.Fatal("restarted first round (hasResumed) without unconfirmed mark must trigger watchTurn")
	}
	if ClassifyResumedPrecheck(true, false, false, false, false, false, false, false, false, false, time.Time{}, time.Time{}) != ResumedPrecheckSkip {
		t.Fatal("ClassifyResumedPrecheck must skip when hasResumed is false")
	}
	if ClassifyResumedPrecheck(true, true, false, false, false, false, false, false, false, false, time.Time{}, t0) != ResumedPrecheckProceed {
		t.Fatal("ClassifyResumedPrecheck must proceed for restarted first round with hasResumed=true")
	}
	if skip, rec, prune := CandidateSkip(false, true, true, false, true, false, true); !skip || rec || prune {
		t.Fatalf("ignoreLooked must still honor active retryHold: skip=%v rec=%v prune=%v", skip, rec, prune)
	}
	if skip, rec, prune := CandidateSkip(false, true, true, false, true, true, true); skip || rec || !prune {
		t.Fatalf("ignoreLooked with stale retry must not skip and must prune: skip=%v rec=%v prune=%v", skip, rec, prune)
	}

	// N2: UnconfirmedAcceptWaitDetail names needs_you without "all agents have stopped", and names unreachable/unconfirmed cleanly.
	dBlocked := UnconfirmedAcceptWaitDetail([]proto.Session{{MachineID: "box", Title: "Fix crash", State: proto.StateNeedsYou}})
	if !strings.Contains(dBlocked, "needs_you") || strings.Contains(dBlocked, "all agents have stopped") {
		t.Fatalf("unexpected blocked detail: %q", dBlocked)
	}
	dEmpty := UnconfirmedAcceptWaitDetail(nil)
	if !strings.Contains(dEmpty, "not confirmed yet") || strings.Contains(dEmpty, "waiting for completion judgment") {
		t.Fatalf("unexpected unconfirmed detail: %q", dEmpty)
	}
}

func TestDispatchRecoveredTurnAndReconcileStoppedResumed(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	resumed := t0.Add(time.Minute)

	// Open transcript turn in forAccept mode stays refused (calls markLooked, not finishOpenAccept), even if checkCovered.
	openCalled, lookedCalled, clearedCheck := false, false, false
	DispatchRecoveredTurn(true, false, false, false, false, false, false, false, true,
		[]proto.Item{{ID: "u1", Role: "user", Kind: proto.KindText, Text: "More work", TS: resumed}},
		func() { openCalled = true }, func() { lookedCalled = true }, nil, nil, nil, nil, nil, func() { clearedCheck = true }, nil, nil)
	if openCalled || !lookedCalled || clearedCheck {
		t.Fatalf("open transcript turn in forAccept: openCalled=%v lookedCalled=%v clearedCheck=%v", openCalled, lookedCalled, clearedCheck)
	}

	// checkCovered in forAccept mode with closed/settled transcript clears resumed_at without re-running settleTurn.
	recoveredCheck := false
	DispatchRecoveredTurn(true, true, false, false, false, false, false, false, true, nil,
		nil, nil, func() { recoveredCheck = true }, nil, nil, nil,
		func() int { t.Fatal("must not re-settle when check already covers resumed_at"); return 0 },
		func() { clearedCheck = true }, nil, nil)
	if !clearedCheck || !recoveredCheck {
		t.Fatalf("checkCovered clear: cleared=%v recovered=%v", clearedCheck, recoveredCheck)
	}

	// settleRefused clears resumed_at and records durable recovery.
	cleared, recovered := false, false
	DispatchRecoveredTurn(false, true, false, false, false, false, false, false, false, nil,
		nil, nil, func() { recovered = true }, nil, nil, nil,
		func() int { return RecoveredSettleRefused },
		func() { cleared = true }, nil, nil)
	if !cleared || !recovered {
		t.Fatalf("settleRefused: cleared=%v recovered=%v", cleared, recovered)
	}

	// ReconcileStoppedResumed evaluates reachAgents lazily only when guards pass.
	reachedCalled := false
	sendAfter := resumed.Add(5 * time.Second)
	ReconcileStoppedResumed(resumed, "done", resumed.Add(2*time.Second), true, true, false, t0, true, false, false, false, false, true, resumed.Add(3*time.Second), &sendAfter, t0, nil,
		func() (bool, bool) { reachedCalled = true; return false, true },
		func() { t.Fatal("must not finish when send after checkAt/resumed_at is unresolved") },
		func() { t.Fatal("must not recover when send after checkAt/resumed_at is unresolved") })
	if reachedCalled {
		t.Fatal("reachAgents must not be called when guards block reconciliation")
	}
	// When checkAt is strictly after followedUpAt (follow-up sent before check), reconciliation proceeds.
	finishedAfterMergedCheck := false
	ReconcileStoppedResumed(resumed, "", time.Time{}, false, false, false, time.Time{}, false, false, false, false, false, true, sendAfter.Add(time.Minute), &sendAfter, t0, nil,
		func() (bool, bool) { return false, true },
		func() { finishedAfterMergedCheck = true },
		func() { t.Fatal("expected finish when no live agents remain") })
	if !finishedAfterMergedCheck {
		t.Fatal("expected finish when checkAt > followedUpAt and archived agent is gone")
	}
}

func TestCheckStaleAccept(t *testing.T) {
	errWork := errors.New("working")
	errRef := errors.New("refused")

	// Neither resumed nor suppressed compaction work: skips activeWorking probe entirely.
	probed := false
	if err := CheckStaleAccept(false, false, true, func() bool { probed = true; return true }, nil, func() error { return errWork }, nil, nil); err != nil || probed {
		t.Fatalf("ordinary task: err=%v probed=%v", err, probed)
	}

	// Suppressed compaction list edge with active working row: refuses accept (M1a).
	confirmed := false
	if err := CheckStaleAccept(false, true, true, func() bool { return true }, func() bool { confirmed = true; return true }, func() error { return errWork }, nil, nil); err != errWork || confirmed {
		t.Fatalf("suppressed while working: err=%v confirmed=%v", err, confirmed)
	}

	// Suppressed compaction list edge when transcript verification fails closed: stays refused.
	if err := CheckStaleAccept(false, true, true, func() bool { return false }, func() bool { return false }, func() error { return errWork }, nil, nil); err != errWork {
		t.Fatalf("suppressed unconfirmed idle: err=%v, want errWork", err)
	}

	// Suppressed compaction list edge once confirmed idle: allows accept.
	if err := CheckStaleAccept(false, true, true, func() bool { return false }, func() bool { confirmed = true; return true }, func() error { return errWork }, nil, nil); err != nil || !confirmed {
		t.Fatalf("suppressed after confirmed idle: err=%v confirmed=%v", err, confirmed)
	}

	// Resumed round with active working row: refuses without reconciling.
	reconciled := false
	if err := CheckStaleAccept(true, false, true, func() bool { return true }, nil, func() error { return errWork }, func() error { return errRef }, func() { reconciled = true }); err != errWork || reconciled {
		t.Fatalf("resumed while working: err=%v reconciled=%v", err, reconciled)
	}

	// Resumed round with allowReconcile=false (in-lock check): refuses without calling reconcile.
	if err := CheckStaleAccept(true, false, false, func() bool { return false }, nil, func() error { return errWork }, func() error { return errRef }, func() { reconciled = true }); err != errRef || reconciled {
		t.Fatalf("in-lock resumed check: err=%v reconciled=%v, want errRef/false", err, reconciled)
	}

	// Resumed round with stopped row: reconciles and re-evaluates refusal.
	calls := 0
	if err := CheckStaleAccept(true, false, true, func() bool { return false }, nil, func() error { return errWork }, func() error {
		calls++
		if calls == 1 {
			return errRef
		}
		return nil
	}, func() { reconciled = true }); err != nil || !reconciled || calls != 2 {
		t.Fatalf("resumed reconciled: err=%v reconciled=%v calls=%d", err, reconciled, calls)
	}
}
