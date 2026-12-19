package inboxfollow_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inboxfollow"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

func mustTaskID(t *testing.T, raw string) inboxfollow.FollowTaskID {
	t.Helper()
	v, fail := outcome.Unpack(inboxfollow.ParseFollowTaskID(raw))
	if fail != nil {
		t.Fatalf("ParseFollowTaskID(%q) failed: %v", raw, fail)
	}
	return v
}

func mustExternalRef(t *testing.T, raw string) inboxfollow.ExternalRef {
	t.Helper()
	v, fail := outcome.Unpack(inboxfollow.ParseExternalRef(raw))
	if fail != nil {
		t.Fatalf("ParseExternalRef(%q) failed: %v", raw, fail)
	}
	return v
}

type targetProbe struct {
	kind inboxfollow.TargetKind
	task opt.Option[inboxfollow.FollowTaskID]
	ref  opt.Option[inboxfollow.ExternalRef]
}

func (p *targetProbe) VisitTarget(kind inboxfollow.TargetKind, task opt.Option[inboxfollow.FollowTaskID], ref opt.Option[inboxfollow.ExternalRef]) {
	p.kind, p.task, p.ref = kind, task, ref
}

func probeTarget(t inboxfollow.Target) targetProbe {
	var p targetProbe
	t.Accept(&p)
	return p
}

func TestTargetResolutionAndConflicts(t *testing.T) {
	t.Run("omitted defaults to counterparty", func(t *testing.T) {
		target, fail := outcome.Unpack(inboxfollow.NewTarget(
			opt.None[inboxfollow.TargetKind](),
			opt.None[inboxfollow.FollowTaskID](),
			opt.None[inboxfollow.ExternalRef](),
		))
		if fail != nil {
			t.Fatalf("unexpected failure: %v", fail)
		}
		if !probeTarget(target).kind.IsCounterparty() {
			t.Fatalf("expected counterparty target kind")
		}
		if target.IsTask() {
			t.Fatalf("counterparty target reported IsTask=true")
		}
	})

	t.Run("task_id infers task target kind", func(t *testing.T) {
		tid := mustTaskID(t, "todo-42")
		target, fail := outcome.Unpack(inboxfollow.NewTarget(
			opt.None[inboxfollow.TargetKind](),
			opt.Some(tid),
			opt.None[inboxfollow.ExternalRef](),
		))
		if fail != nil {
			t.Fatalf("unexpected failure: %v", fail)
		}
		if !target.IsTask() || !probeTarget(target).kind.IsTask() || !target.MatchesTask(tid) {
			t.Fatalf("expected inferred task target matching todo-42")
		}
		if target.MatchesTask(mustTaskID(t, "todo-99")) {
			t.Fatalf("matched unrelated task id")
		}
	})

	t.Run("external_ref infers external_entity target kind", func(t *testing.T) {
		ref := mustExternalRef(t, "github:pr/org/repo#12")
		target, fail := outcome.Unpack(inboxfollow.NewTarget(
			opt.None[inboxfollow.TargetKind](),
			opt.None[inboxfollow.FollowTaskID](),
			opt.Some(ref),
		))
		if fail != nil {
			t.Fatalf("unexpected failure: %v", fail)
		}
		if !probeTarget(target).kind.IsExternalEntity() || target.IsTask() {
			t.Fatalf("expected inferred external_entity target kind")
		}
	})

	cases := []struct {
		name string
		kind opt.Option[inboxfollow.TargetKind]
		task opt.Option[inboxfollow.FollowTaskID]
		ref  opt.Option[inboxfollow.ExternalRef]
	}{
		{"counterparty with task_id", opt.Some(inboxfollow.TargetKindCounterparty()), opt.Some(mustTaskID(t, "t1")), opt.None[inboxfollow.ExternalRef]()},
		{"counterparty with external_ref", opt.Some(inboxfollow.TargetKindCounterparty()), opt.None[inboxfollow.FollowTaskID](), opt.Some(mustExternalRef(t, "pr#1"))},
		{"task without task_id", opt.Some(inboxfollow.TargetKindTask()), opt.None[inboxfollow.FollowTaskID](), opt.None[inboxfollow.ExternalRef]()},
		{"task with external_ref", opt.Some(inboxfollow.TargetKindTask()), opt.Some(mustTaskID(t, "t1")), opt.Some(mustExternalRef(t, "pr#1"))},
		{"external_entity without ref", opt.Some(inboxfollow.TargetKindExternalEntity()), opt.None[inboxfollow.FollowTaskID](), opt.None[inboxfollow.ExternalRef]()},
		{"external_entity with task_id", opt.Some(inboxfollow.TargetKindExternalEntity()), opt.Some(mustTaskID(t, "t1")), opt.Some(mustExternalRef(t, "pr#1"))},
		{"both task_id and external_ref without kind", opt.None[inboxfollow.TargetKind](), opt.Some(mustTaskID(t, "t1")), opt.Some(mustExternalRef(t, "pr#1"))},
	}
	for _, tc := range cases {
		t.Run("conflict/"+tc.name, func(t *testing.T) {
			if _, fail := outcome.Unpack(inboxfollow.NewTarget(tc.kind, tc.task, tc.ref)); fail == nil {
				t.Fatalf("expected conflict error for %s", tc.name)
			}
		})
	}
}

func TestClampCheckAtAndSafetyWindows(t *testing.T) {
	nowTime := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	now := instant.At(nowTime)

	cpTarget, _ := outcome.Unpack(inboxfollow.NewTarget(opt.Some(inboxfollow.TargetKindCounterparty()), opt.None[inboxfollow.FollowTaskID](), opt.None[inboxfollow.ExternalRef]()))
	taskTarget, _ := outcome.Unpack(inboxfollow.NewTarget(opt.Some(inboxfollow.TargetKindTask()), opt.Some(mustTaskID(t, "t1")), opt.None[inboxfollow.ExternalRef]()))
	extTarget, _ := outcome.Unpack(inboxfollow.NewTarget(opt.Some(inboxfollow.TargetKindExternalEntity()), opt.None[inboxfollow.FollowTaskID](), opt.Some(mustExternalRef(t, "ticket:1"))))

	if got := inboxfollow.ClampCheckAt(now, opt.None[instant.Instant](), cpTarget); got != instant.At(nowTime.Add(24*time.Hour)) {
		t.Fatalf("counterparty default did not equal now+24h")
	}
	if got := inboxfollow.ClampCheckAt(now, opt.None[instant.Instant](), extTarget); got != instant.At(nowTime.Add(24*time.Hour)) {
		t.Fatalf("external_entity default did not equal now+24h")
	}
	if got := inboxfollow.ClampCheckAt(now, opt.None[instant.Instant](), taskTarget); got != instant.At(nowTime.Add(72*time.Hour)) {
		t.Fatalf("task default did not equal now+72h")
	}

	if got := inboxfollow.ClampCheckAt(now, opt.Some(instant.At(nowTime.Add(-time.Hour))), taskTarget); got != instant.At(nowTime.Add(30*time.Minute)) {
		t.Fatalf("past time was not clamped to +30m")
	}
	if got := inboxfollow.ClampCheckAt(now, opt.Some(instant.At(nowTime.Add(30*24*time.Hour))), taskTarget); got != instant.At(nowTime.Add(14*24*time.Hour)) {
		t.Fatalf("far future time was not clamped to +14d")
	}
	inBounds := instant.At(nowTime.Add(6 * time.Hour))
	if got := inboxfollow.ClampCheckAt(now, opt.Some(inBounds), taskTarget); got != inBounds {
		t.Fatalf("in-bounds time was modified")
	}
}

func TestTaskEventDedupKeyUniqueness(t *testing.T) {
	t1 := mustTaskID(t, "todo-1")
	t2 := mustTaskID(t, "todo-2")
	s1 := inboxfollow.ParseEventStamp("1700000000000000000")
	s2 := inboxfollow.ParseEventStamp("1700000000000000001")

	kDone1 := inboxfollow.NewTaskEventDedupKey(t1, inboxfollow.TaskEventKindDone(), s1)
	kDone1Again := inboxfollow.NewTaskEventDedupKey(t1, inboxfollow.TaskEventKindDone(), s1)
	kCancel1 := inboxfollow.NewTaskEventDedupKey(t1, inboxfollow.TaskEventKindCancelled(), s1)
	kFail1 := inboxfollow.NewTaskEventDedupKey(t1, inboxfollow.TaskEventKindFailedStart(), s1)
	kDone1Later := inboxfollow.NewTaskEventDedupKey(t1, inboxfollow.TaskEventKindDone(), s2)
	kDone2 := inboxfollow.NewTaskEventDedupKey(t2, inboxfollow.TaskEventKindDone(), s1)

	if !kDone1.Equal(kDone1Again) {
		t.Fatalf("identical inputs produced different dedup keys")
	}
	for name, other := range map[string]inboxfollow.DedupKey{
		"cancelled":   kCancel1,
		"failedStart": kFail1,
		"laterStamp":  kDone1Later,
		"otherTask":   kDone2,
	} {
		if kDone1.Equal(other) {
			t.Fatalf("dedup key collision against %s", name)
		}
	}
}

func TestDecideTaskTerminalOutcomeMatrix(t *testing.T) {
	decide := func(
		t *testing.T,
		ev inboxfollow.TaskEventKind,
		elig inboxfollow.ItemEligibility,
		settle inboxfollow.SettlementState,
		reply inboxfollow.ReplyObligation,
		link inboxfollow.TaskWaitLink,
		twin inboxfollow.TwinState,
	) inboxfollow.TerminalDecision {
		t.Helper()
		ctxVal, fail := outcome.Unpack(
			inboxfollow.NewTerminalContextBuilder(ev, elig, settle).Work(reply, link, twin).Build(),
		)
		if fail != nil {
			t.Fatalf("Build failed: %v", fail)
		}
		return inboxfollow.DecideTaskTerminalOutcome(ctxVal)
	}

	cases := []struct {
		name   string
		ev     inboxfollow.TaskEventKind
		elig   inboxfollow.ItemEligibility
		settle inboxfollow.SettlementState
		reply  inboxfollow.ReplyObligation
		link   inboxfollow.TaskWaitLink
		twin   inboxfollow.TwinState
		want   inboxfollow.TerminalDecision
	}{
		{
			name:   "blocked item is always noop",
			ev:     inboxfollow.TaskEventKindDone(),
			elig:   inboxfollow.ItemEligibilityBlocked(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationNone(),
			link:   inboxfollow.TaskWaitLinkExplicit(),
			twin:   inboxfollow.TwinStateReady(),
			want:   inboxfollow.TerminalDecisionNoop(),
		},
		{
			name:   "in-flight turn defers without dropping",
			ev:     inboxfollow.TaskEventKindDone(),
			elig:   inboxfollow.ItemEligibilityInFlight(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationOwed(),
			link:   inboxfollow.TaskWaitLinkExplicit(),
			twin:   inboxfollow.TwinStateReady(),
			want:   inboxfollow.TerminalDecisionDefer(),
		},
		{
			name:   "duplicate dedup key is noop",
			ev:     inboxfollow.TaskEventKindDone(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateDuplicateEvent(),
			reply:  inboxfollow.ReplyObligationOwed(),
			link:   inboxfollow.TaskWaitLinkExplicit(),
			twin:   inboxfollow.TwinStateReady(),
			want:   inboxfollow.TerminalDecisionNoop(),
		},
		{
			name:   "done after manual reopen does not re-archive",
			ev:     inboxfollow.TaskEventKindDone(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateAlreadySettled(),
			reply:  inboxfollow.ReplyObligationNone(),
			link:   inboxfollow.TaskWaitLinkImplicit(),
			twin:   inboxfollow.TwinStateAbsent(),
			want:   inboxfollow.TerminalDecisionNoop(),
		},
		{
			name:   "path A: done with no reply obligation archives even with ready twin",
			ev:     inboxfollow.TaskEventKindDone(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationNone(),
			link:   inboxfollow.TaskWaitLinkImplicit(),
			twin:   inboxfollow.TwinStateReady(),
			want:   inboxfollow.TerminalDecisionArchiveDeterministic(),
		},
		{
			name:   "path B: done with reply obligation wakes ready twin once",
			ev:     inboxfollow.TaskEventKindDone(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationOwed(),
			link:   inboxfollow.TaskWaitLinkExplicit(),
			twin:   inboxfollow.TwinStateReady(),
			want:   inboxfollow.TerminalDecisionWakeTwinOnce(),
		},
		{
			name:   "path C: done with reply obligation surfaces due when twin absent",
			ev:     inboxfollow.TaskEventKindDone(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationOwed(),
			link:   inboxfollow.TaskWaitLinkExplicit(),
			twin:   inboxfollow.TwinStateAbsent(),
			want:   inboxfollow.TerminalDecisionSurfaceOwnerDue(),
		},
		{
			name:   "path C: done with reply obligation surfaces due when twin disabled/blocked",
			ev:     inboxfollow.TaskEventKindDone(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationOwed(),
			link:   inboxfollow.TaskWaitLinkImplicit(),
			twin:   inboxfollow.TwinStateSessionUnavailable(),
			want:   inboxfollow.TerminalDecisionSurfaceOwnerDue(),
		},
		{
			name:   "cancelled never archives deterministically; implicit without twin is noop",
			ev:     inboxfollow.TaskEventKindCancelled(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationNone(),
			link:   inboxfollow.TaskWaitLinkImplicit(),
			twin:   inboxfollow.TwinStateAbsent(),
			want:   inboxfollow.TerminalDecisionNoop(),
		},
		{
			name:   "cancelled with explicit task follow and absent twin surfaces due",
			ev:     inboxfollow.TaskEventKindCancelled(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationNone(),
			link:   inboxfollow.TaskWaitLinkExplicit(),
			twin:   inboxfollow.TwinStateAbsent(),
			want:   inboxfollow.TerminalDecisionSurfaceOwnerDue(),
		},
		{
			name:   "cancelled with ready twin wakes twin once",
			ev:     inboxfollow.TaskEventKindCancelled(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationNone(),
			link:   inboxfollow.TaskWaitLinkImplicit(),
			twin:   inboxfollow.TwinStateReady(),
			want:   inboxfollow.TerminalDecisionWakeTwinOnce(),
		},
		{
			name:   "failed_start with explicit follow wakes ready twin once",
			ev:     inboxfollow.TaskEventKindFailedStart(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationNone(),
			link:   inboxfollow.TaskWaitLinkExplicit(),
			twin:   inboxfollow.TwinStateReady(),
			want:   inboxfollow.TerminalDecisionWakeTwinOnce(),
		},
		{
			name:   "failed_start with session unavailable surfaces due",
			ev:     inboxfollow.TaskEventKindFailedStart(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationNone(),
			link:   inboxfollow.TaskWaitLinkImplicit(),
			twin:   inboxfollow.TwinStateSessionUnavailable(),
			want:   inboxfollow.TerminalDecisionSurfaceOwnerDue(),
		},
		{
			name:   "otherOpenTask blocks implicit Path A archive",
			ev:     inboxfollow.TaskEventKindDone(),
			elig:   inboxfollow.ItemEligibilityOtherOpenTask(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationNone(),
			link:   inboxfollow.TaskWaitLinkImplicit(),
			twin:   inboxfollow.TwinStateAbsent(),
			want:   inboxfollow.TerminalDecisionNoop(),
		},
		{
			name:   "otherOpenTask does not mute explicit follow(task) on done",
			ev:     inboxfollow.TaskEventKindDone(),
			elig:   inboxfollow.ItemEligibilityOtherOpenTask(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationNone(),
			link:   inboxfollow.TaskWaitLinkExplicit(),
			twin:   inboxfollow.TwinStateReady(),
			want:   inboxfollow.TerminalDecisionWakeTwinOnce(),
		},
		{
			name:   "otherOpenTask does not mute explicit follow(task) on cancelled",
			ev:     inboxfollow.TaskEventKindCancelled(),
			elig:   inboxfollow.ItemEligibilityOtherOpenTask(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationOwed(),
			link:   inboxfollow.TaskWaitLinkExplicit(),
			twin:   inboxfollow.TwinStateReady(),
			want:   inboxfollow.TerminalDecisionWakeTwinOnce(),
		},
		{
			name:   "alreadySettled does not block reopened ReplyObligationOwed with fresh event",
			ev:     inboxfollow.TaskEventKindDone(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateAlreadySettled(),
			reply:  inboxfollow.ReplyObligationOwed(),
			link:   inboxfollow.TaskWaitLinkExplicit(),
			twin:   inboxfollow.TwinStateReady(),
			want:   inboxfollow.TerminalDecisionWakeTwinOnce(),
		},
		{
			name:   "twinPending defers instead of downgrading to Path C",
			ev:     inboxfollow.TaskEventKindDone(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationOwed(),
			link:   inboxfollow.TaskWaitLinkExplicit(),
			twin:   inboxfollow.TwinStatePending(),
			want:   inboxfollow.TerminalDecisionDefer(),
		},
		{
			name:   "twinPending defers cancelled event",
			ev:     inboxfollow.TaskEventKindCancelled(),
			elig:   inboxfollow.ItemEligibilityEligible(),
			settle: inboxfollow.SettlementStateFresh(),
			reply:  inboxfollow.ReplyObligationNone(),
			link:   inboxfollow.TaskWaitLinkExplicit(),
			twin:   inboxfollow.TwinStatePending(),
			want:   inboxfollow.TerminalDecisionDefer(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := decide(t, tc.ev, tc.elig, tc.settle, tc.reply, tc.link, tc.twin)
			if got != tc.want {
				t.Fatalf("decision = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestSanitizeUnicodeLengthChangingAndDeepNesting(t *testing.T) {
	if got := inboxfollow.ParseSanitizedTitle("İ<"); got.Empty() {
		t.Fatalf("expected non-empty sanitized title for U+0130 + '<'")
	}
	if got := inboxfollow.ParseSanitizedSummary("Ω<persona-system>x</persona-system>"); got.Empty() {
		t.Fatalf("expected non-empty sanitized summary for U+2126 + tag")
	}
	deep := strings.Repeat("<persona-", 10) + "safe" + strings.Repeat(">", 10)
	if got := inboxfollow.ParseSanitizedSummary(deep); got.Empty() {
		t.Fatalf("expected non-empty sanitized summary for 10-layer nested tag")
	}
	reconstructed := "<persona-a>x</persona-a>"
	for range 10 {
		reconstructed = "<pe" + reconstructed + "rsona-sys>drop</persona-sys>"
	}
	if got := inboxfollow.ParseSanitizedSummary("ok " + reconstructed); got.Empty() {
		t.Fatalf("expected remaining safe text after deep reconstructed tag strip")
	}
}

func TestTaskProgressDedupKeyDistinctFromTerminal(t *testing.T) {
	t1 := mustTaskID(t, "todo-1")
	s1 := inboxfollow.ParseEventStamp("sup:parked:1700000000000000000")
	s2 := inboxfollow.ParseEventStamp("sup:parked:1700000000000000001")

	kBlocked := inboxfollow.NewTaskProgressDedupKey(t1, inboxfollow.TaskProgressKindBlocked(), s1)
	kBlockedAgain := inboxfollow.NewTaskProgressDedupKey(t1, inboxfollow.TaskProgressKindBlocked(), s1)
	kNeedsOwner := inboxfollow.NewTaskProgressDedupKey(t1, inboxfollow.TaskProgressKindNeedsOwner(), s1)
	kBlockedNext := inboxfollow.NewTaskProgressDedupKey(t1, inboxfollow.TaskProgressKindBlocked(), s2)
	kTerminalDone := inboxfollow.NewTaskEventDedupKey(t1, inboxfollow.TaskEventKindDone(), s1)

	if !kBlocked.Equal(kBlockedAgain) {
		t.Fatalf("identical progress inputs produced different dedup keys")
	}
	for name, other := range map[string]inboxfollow.DedupKey{
		"needs_owner":  kNeedsOwner,
		"next_stamp":   kBlockedNext,
		"terminalDone": kTerminalDone,
	} {
		if kBlocked.Equal(other) {
			t.Fatalf("progress dedup key collided with %s", name)
		}
	}
	if got, fail := outcome.Unpack(inboxfollow.ParseTaskProgressKind("blocked")); fail != nil || !got.IsBlocked() {
		t.Fatalf("ParseTaskProgressKind(blocked) = %v, %v", got, fail)
	}
	if got, fail := outcome.Unpack(inboxfollow.ParseTaskProgressKind("needs_owner")); fail != nil || !got.IsNeedsOwner() {
		t.Fatalf("ParseTaskProgressKind(needs_owner) = %v, %v", got, fail)
	}
	if _, fail := outcome.Unpack(inboxfollow.ParseTaskProgressKind("rework")); fail == nil {
		t.Fatalf("expected ParseTaskProgressKind(rework) to fail")
	}
}

func TestDecideTaskProgressSignalMatrix(t *testing.T) {
	decide := func(
		t *testing.T,
		kind inboxfollow.TaskProgressKind,
		elig inboxfollow.ItemEligibility,
		settle inboxfollow.SettlementState,
		link inboxfollow.TaskWaitLink,
		budget inboxfollow.FollowBudget,
		syncNeed inboxfollow.ExternalSyncNeed,
		twin inboxfollow.TwinState,
		cooldown inboxfollow.ProgressWakeCooldown,
	) inboxfollow.ProgressDecision {
		t.Helper()
		var zeroCooldown inboxfollow.ProgressWakeCooldown
		if cooldown == zeroCooldown {
			cooldown = inboxfollow.ProgressWakeCooldownReady()
		}
		ctxVal, fail := outcome.Unpack(
			inboxfollow.NewProgressContextBuilder(kind, elig, settle).
				Follow(link, budget, syncNeed).
				Twin(twin, cooldown).
				Build(),
		)
		if fail != nil {
			t.Fatalf("Build failed: %v", fail)
		}
		return inboxfollow.DecideTaskProgressSignal(ctxVal)
	}

	cases := []struct {
		name     string
		kind     inboxfollow.TaskProgressKind
		elig     inboxfollow.ItemEligibility
		settle   inboxfollow.SettlementState
		link     inboxfollow.TaskWaitLink
		budget   inboxfollow.FollowBudget
		syncNeed inboxfollow.ExternalSyncNeed
		twin     inboxfollow.TwinState
		cooldown inboxfollow.ProgressWakeCooldown
		want     inboxfollow.ProgressDecision
	}{
		{
			name:     "ineligible item is always noop",
			kind:     inboxfollow.TaskProgressKindBlocked(),
			elig:     inboxfollow.ItemEligibilityBlocked(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedWanted(),
			twin:     inboxfollow.TwinStateReady(),
			want:     inboxfollow.ProgressDecisionNoop(),
		},
		{
			name:     "implicit link without explicit follow(task) is always noop",
			kind:     inboxfollow.TaskProgressKindBlocked(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkImplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedWanted(),
			twin:     inboxfollow.TwinStateReady(),
			want:     inboxfollow.ProgressDecisionNoop(),
		},
		{
			name:     "in-flight turn defers without stamping dedup",
			kind:     inboxfollow.TaskProgressKindBlocked(),
			elig:     inboxfollow.ItemEligibilityInFlight(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedNone(),
			twin:     inboxfollow.TwinStateReady(),
			want:     inboxfollow.ProgressDecisionDefer(),
		},
		{
			name:     "duplicate transition is noop",
			kind:     inboxfollow.TaskProgressKindBlocked(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateDuplicateEvent(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedNone(),
			twin:     inboxfollow.TwinStateReady(),
			want:     inboxfollow.ProgressDecisionNoop(),
		},
		{
			name:     "blocked with budget and ready twin wakes twin once",
			kind:     inboxfollow.TaskProgressKindBlocked(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedNone(),
			twin:     inboxfollow.TwinStateReady(),
			want:     inboxfollow.ProgressDecisionWakeTwinOnce(),
		},
		{
			name:     "blocked during wake cooldown records chain only without waking twin",
			kind:     inboxfollow.TaskProgressKindBlocked(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedWanted(),
			twin:     inboxfollow.TwinStateReady(),
			cooldown: inboxfollow.ProgressWakeCooldownCoolingDown(),
			want:     inboxfollow.ProgressDecisionRecordChainOnly(),
		},
		{
			name:     "blocked with exhausted checks still surfaces follow_up_ask even during cooldown",
			kind:     inboxfollow.TaskProgressKindBlocked(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetExhausted(),
			syncNeed: inboxfollow.ExternalSyncNeedWanted(),
			twin:     inboxfollow.TwinStateReady(),
			cooldown: inboxfollow.ProgressWakeCooldownCoolingDown(),
			want:     inboxfollow.ProgressDecisionSurfaceFollowUpAsk(),
		},
		{
			name:     "blocked with pending twin policy defers",
			kind:     inboxfollow.TaskProgressKindBlocked(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedNone(),
			twin:     inboxfollow.TwinStatePending(),
			want:     inboxfollow.ProgressDecisionDefer(),
		},
		{
			name:     "blocked with twin disabled downgrades to surface owner due",
			kind:     inboxfollow.TaskProgressKindBlocked(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedNone(),
			twin:     inboxfollow.TwinStateSessionUnavailable(),
			want:     inboxfollow.ProgressDecisionSurfaceOwnerDue(),
		},
		{
			name:     "blocked with absent twin downgrades to surface owner due",
			kind:     inboxfollow.TaskProgressKindBlocked(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedNone(),
			twin:     inboxfollow.TwinStateAbsent(),
			want:     inboxfollow.ProgressDecisionSurfaceOwnerDue(),
		},
		{
			name:     "blocked with exhausted checks (>=3) hands back to owner as follow_up_ask",
			kind:     inboxfollow.TaskProgressKindBlocked(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetExhausted(),
			syncNeed: inboxfollow.ExternalSyncNeedWanted(),
			twin:     inboxfollow.TwinStateReady(),
			want:     inboxfollow.ProgressDecisionSurfaceFollowUpAsk(),
		},
		{
			name:     "needs_owner without external sync records chain only (no double notification)",
			kind:     inboxfollow.TaskProgressKindNeedsOwner(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedNone(),
			twin:     inboxfollow.TwinStateReady(),
			want:     inboxfollow.ProgressDecisionRecordChainOnly(),
		},
		{
			name:     "needs_owner with external sync and ready twin wakes twin once",
			kind:     inboxfollow.TaskProgressKindNeedsOwner(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedWanted(),
			twin:     inboxfollow.TwinStateReady(),
			want:     inboxfollow.ProgressDecisionWakeTwinOnce(),
		},
		{
			name:     "needs_owner during wake cooldown records chain only without waking twin",
			kind:     inboxfollow.TaskProgressKindNeedsOwner(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedWanted(),
			twin:     inboxfollow.TwinStateReady(),
			cooldown: inboxfollow.ProgressWakeCooldownCoolingDown(),
			want:     inboxfollow.ProgressDecisionRecordChainOnly(),
		},
		{
			name:     "needs_owner with external sync and pending twin defers",
			kind:     inboxfollow.TaskProgressKindNeedsOwner(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedWanted(),
			twin:     inboxfollow.TwinStatePending(),
			want:     inboxfollow.ProgressDecisionDefer(),
		},
		{
			name:     "needs_owner with external sync but twin disabled records chain only (never surfaces owner due)",
			kind:     inboxfollow.TaskProgressKindNeedsOwner(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			syncNeed: inboxfollow.ExternalSyncNeedWanted(),
			twin:     inboxfollow.TwinStateSessionUnavailable(),
			want:     inboxfollow.ProgressDecisionRecordChainOnly(),
		},
		{
			name:     "needs_owner with external sync but checks>=3 records chain only",
			kind:     inboxfollow.TaskProgressKindNeedsOwner(),
			elig:     inboxfollow.ItemEligibilityEligible(),
			settle:   inboxfollow.SettlementStateFresh(),
			link:     inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetExhausted(),
			syncNeed: inboxfollow.ExternalSyncNeedWanted(),
			twin:     inboxfollow.TwinStateReady(),
			want:     inboxfollow.ProgressDecisionRecordChainOnly(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := decide(t, tc.kind, tc.elig, tc.settle, tc.link, tc.budget, tc.syncNeed, tc.twin, tc.cooldown)
			if got != tc.want {
				t.Fatalf("decision = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDecideTaskRecoveryMatrix(t *testing.T) {
	decide := func(
		t *testing.T,
		elig inboxfollow.ItemEligibility,
		waitLink inboxfollow.TaskWaitLink,
		budget inboxfollow.FollowBudget,
		link inboxfollow.RecoveryLinkState,
		health inboxfollow.RecoveryTaskHealth,
		proof inboxfollow.RecoveryProgressProof,
	) inboxfollow.RecoveryDecision {
		t.Helper()
		ctxVal, fail := outcome.Unpack(
			inboxfollow.NewRecoveryContextBuilder(elig, waitLink, budget).
				Recovery(link, health, proof).
				Build(),
		)
		if fail != nil {
			t.Fatalf("Build failed: %v", fail)
		}
		return inboxfollow.DecideTaskRecovery(ctxVal)
	}

	cases := []struct {
		name     string
		elig     inboxfollow.ItemEligibility
		waitLink inboxfollow.TaskWaitLink
		budget   inboxfollow.FollowBudget
		link     inboxfollow.RecoveryLinkState
		health   inboxfollow.RecoveryTaskHealth
		proof    inboxfollow.RecoveryProgressProof
		want     inboxfollow.RecoveryDecision
	}{
		{
			name:     "all guards satisfied self-heals to waiting",
			elig:     inboxfollow.ItemEligibilityEligible(),
			waitLink: inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetExhausted(),
			link:     inboxfollow.RecoveryLinkStateConfirmed(),
			health:   inboxfollow.RecoveryTaskHealthHealthy(),
			proof:    inboxfollow.RecoveryProgressProofProven(),
			want:     inboxfollow.RecoveryDecisionSelfHealToWaiting(),
		},
		{
			name:     "blocked item eligibility is noop",
			elig:     inboxfollow.ItemEligibilityBlocked(),
			waitLink: inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetExhausted(),
			link:     inboxfollow.RecoveryLinkStateConfirmed(),
			health:   inboxfollow.RecoveryTaskHealthHealthy(),
			proof:    inboxfollow.RecoveryProgressProofProven(),
			want:     inboxfollow.RecoveryDecisionNoop(),
		},
		{
			name:     "in-flight item eligibility is noop",
			elig:     inboxfollow.ItemEligibilityInFlight(),
			waitLink: inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetExhausted(),
			link:     inboxfollow.RecoveryLinkStateConfirmed(),
			health:   inboxfollow.RecoveryTaskHealthHealthy(),
			proof:    inboxfollow.RecoveryProgressProofProven(),
			want:     inboxfollow.RecoveryDecisionNoop(),
		},
		{
			name:     "implicit wait link is noop",
			elig:     inboxfollow.ItemEligibilityEligible(),
			waitLink: inboxfollow.TaskWaitLinkImplicit(),
			budget:   inboxfollow.FollowBudgetExhausted(),
			link:     inboxfollow.RecoveryLinkStateConfirmed(),
			health:   inboxfollow.RecoveryTaskHealthHealthy(),
			proof:    inboxfollow.RecoveryProgressProofProven(),
			want:     inboxfollow.RecoveryDecisionNoop(),
		},
		{
			name:     "non-exhausted budget is noop",
			elig:     inboxfollow.ItemEligibilityEligible(),
			waitLink: inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetAvailable(),
			link:     inboxfollow.RecoveryLinkStateConfirmed(),
			health:   inboxfollow.RecoveryTaskHealthHealthy(),
			proof:    inboxfollow.RecoveryProgressProofProven(),
			want:     inboxfollow.RecoveryDecisionNoop(),
		},
		{
			name:     "unconfirmed or rejected task link is noop",
			elig:     inboxfollow.ItemEligibilityEligible(),
			waitLink: inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetExhausted(),
			link:     inboxfollow.RecoveryLinkStateUnconfirmed(),
			health:   inboxfollow.RecoveryTaskHealthHealthy(),
			proof:    inboxfollow.RecoveryProgressProofProven(),
			want:     inboxfollow.RecoveryDecisionNoop(),
		},
		{
			name:     "unhealthy task is noop",
			elig:     inboxfollow.ItemEligibilityEligible(),
			waitLink: inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetExhausted(),
			link:     inboxfollow.RecoveryLinkStateConfirmed(),
			health:   inboxfollow.RecoveryTaskHealthUnhealthy(),
			proof:    inboxfollow.RecoveryProgressProofProven(),
			want:     inboxfollow.RecoveryDecisionNoop(),
		},
		{
			name:     "unproven progress is noop",
			elig:     inboxfollow.ItemEligibilityEligible(),
			waitLink: inboxfollow.TaskWaitLinkExplicit(),
			budget:   inboxfollow.FollowBudgetExhausted(),
			link:     inboxfollow.RecoveryLinkStateConfirmed(),
			health:   inboxfollow.RecoveryTaskHealthHealthy(),
			proof:    inboxfollow.RecoveryProgressProofUnproven(),
			want:     inboxfollow.RecoveryDecisionNoop(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := decide(t, tc.elig, tc.waitLink, tc.budget, tc.link, tc.health, tc.proof)
			if got != tc.want {
				t.Fatalf("decision = %+v, want %+v", got, tc.want)
			}
		})
	}
}
