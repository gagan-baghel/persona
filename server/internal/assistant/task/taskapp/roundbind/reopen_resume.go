package roundbind

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Actions returned by DecideRecoveredTurn when recoverUnjudgedResumed matches the latest closed
// transcript turn to the turn ledger entry.
const (
	// StoppedResumedWait keeps resumed_at and records only in-memory dedup (markResumedLooked)
	// because a judgment retry or deferred action is still pending on the ledger.
	StoppedResumedWait = iota
	// StoppedResumedKeepRecovered keeps resumed_at and records durable dedup (markResumedRecovered)
	// across restarts because the latest closed turn was interrupted with no later done report.
	StoppedResumedKeepRecovered
	// StoppedResumedClear clears stale resumed_at and records durable dedup.
	StoppedResumedClear
	// StoppedResumedResume records durable dedup and resumes judging an unjudged closed turn.
	StoppedResumedResume
	// StoppedResumedRejudge discards a stale judgment, records durable dedup, and re-judges.
	StoppedResumedRejudge
	// StoppedResumedAutoFinish records durable dedup and judges a post-turn done report.
	StoppedResumedAutoFinish
)

// Outcomes returned by ClassifyUnconfirmedEnd when a task with an unconfirmed idle-compaction
// list edge is re-checked against its session transcript.
const (
	// UnconfirmedIdleCompaction means the agent is idle with no open turn and no new closed turn.
	UnconfirmedIdleCompaction = iota
	// UnconfirmedStillOpen means the transcript shows an open turn or is awaiting an answer.
	UnconfirmedStillOpen
	// UnconfirmedRealTurn means a new closed turn finished after the compaction tail and must be judged.
	UnconfirmedRealTurn
)

// idleCompactionMaxSkew bounds the transcript-tail fallback for older nodes that do not emit an
// explicit proto.Compaction flag so an older compaction notice can never match a later real prompt.
const (
	idleCompactionBackWindow    = 30 * time.Second
	idleCompactionForwardWindow = 5 * time.Second
)

// EffectiveReopenedWork returns the effective work timestamp for a reopened task when an in-memory
// working start is missing or predates reopenedAt, using a post-reopen report_to_supervisor(done)
// or resumed_at marker as evidence that work ran after reopening.
func EffectiveReopenedWork(reopenedAt *time.Time, work time.Time, worked bool, resumedAt *time.Time, reportKind string, reportAt time.Time) (time.Time, bool) {
	if reopenedAt == nil || (worked && work.After(*reopenedAt)) {
		return work, worked
	}
	if reportKind == "done" && reportAt.After(*reopenedAt) {
		return reportAt, true
	}
	if resumedAt != nil && resumedAt.After(*reopenedAt) {
		return *resumedAt, true
	}
	return work, worked
}

// IsStandaloneCompactionRow reports whether a session list row represents standalone compaction
// maintenance (actively running, or a trailing working poll immediately after completion before
// the terminal spinner clears) that must not emit a new work edge.
func IsStandaloneCompactionRow(c *proto.Compaction, status string, updatedAt time.Time) bool {
	if c.Running() {
		return true
	}
	return c != nil && c.State == proto.CompactionDone && c.FinishedAt != nil &&
		status == proto.StatusWorking && !updatedAt.After(*c.FinishedAt)
}

// HasActiveWorkingRow reports whether any active task session row is currently running or blocked
// on a pending interaction (excluding explicit standalone compaction maintenance rows). Used to
// refuse task_review(accepted) while an agent is actively working or waiting on a permission
// prompt even if resumed_at has not been set yet.
func HasActiveWorkingRow(sessions []proto.Session) bool {
	for _, c := range sessions {
		if c.Status == proto.StatusBlocked || c.State == proto.StateNeedsYou || c.PendingInteractions > 0 || c.Starting ||
			c.Work != nil && c.Work.Phase == proto.WorkBlocked && c.Work.InteractionID != "" {
			return true
		}
		if (c.Status == proto.StatusWorking || c.State == proto.StateWorking) &&
			!IsStandaloneCompactionRow(c.Compaction, c.Status, c.UpdatedAt) {
			return true
		}
	}
	return false
}

// IsIdleCompactionListEdge reports whether a session-list working edge on an idle supervised task
// corresponds solely to a recent trailing compaction notice after an already-closed turn, returning
// that closed turn key when matched. Both the compaction notice timestamp and the session row
// timestamp must be non-zero and within the bounded skew window so an older compaction never
// suppresses a later real prompt.
func IsIdleCompactionListEdge(items []proto.Item, at time.Time, hasTurn bool, turnKey string) (string, bool) {
	key, noticeAt, ok := transcript.CompactionTailNoticeAt(items)
	if !ok || noticeAt.IsZero() || at.IsZero() {
		return "", false
	}
	if hasTurn && turnKey != "" && turnKey != key {
		return "", false
	}
	if noticeAt.Before(at.Add(-idleCompactionBackWindow)) || noticeAt.After(at.Add(idleCompactionForwardWindow)) {
		return "", false
	}
	return key, true
}

// ClassifyUnconfirmedEnd determines whether a transcript read after an unconfirmed idle-compaction
// list edge proves an in-flight turn (UnconfirmedStillOpen), a newly completed real turn
// (UnconfirmedRealTurn), or genuine idle compaction with no new work (UnconfirmedIdleCompaction).
func ClassifyUnconfirmedEnd(suppressedKey, endKey string, closed, awaitingAnswer, matchesLedger bool, items []proto.Item) int {
	if awaitingAnswer || transcript.HasOpenTurn(items) {
		return UnconfirmedStillOpen
	}
	if closed {
		isNew := !matchesLedger
		if suppressedKey != "" && endKey != "" {
			isNew = endKey != suppressedKey
		}
		if isNew {
			return UnconfirmedRealTurn
		}
	}
	return UnconfirmedIdleCompaction
}

// ConfirmUnconfirmedIdle verifies whether every active agent of a task with a persisted
// unconfirmed compaction edge is now genuinely idle with no open turn or new closed turn.
// Unreachable, active, blocked, unreadable, open, or newly-finished agents fail closed (returning
// false and invoking onNewTurn for newly closed turns); only confirmed idle compaction calls
// clearUnconfirmed and returns true.
func ConfirmUnconfirmedIdle(
	suppressedKey string,
	reached, hasActive bool,
	sessions []proto.Session,
	sessionBlocked func(proto.Session) bool,
	readTurn func(proto.Session) (endKey string, closed, awaitingAnswer, matchesLedger, lateAbort, read bool, items []proto.Item),
	onNewTurn func(proto.Session),
	clearUnconfirmed func(),
) bool {
	if !reached {
		return false
	}
	if !hasActive {
		clearUnconfirmed()
		return true
	}
	if HasActiveWorkingRow(sessions) {
		return false
	}
	for _, c := range sessions {
		if sessionBlocked != nil && sessionBlocked(c) {
			return false
		}
		endKey, closed, awaitingAnswer, matchesLedger, _, read, items := readTurn(c)
		if !read {
			return false
		}
		switch ClassifyUnconfirmedEnd(suppressedKey, endKey, closed, awaitingAnswer, matchesLedger, items) {
		case UnconfirmedStillOpen:
			return false
		case UnconfirmedRealTurn:
			if onNewTurn != nil {
				onNewTurn(c)
			}
			return false
		}
	}
	clearUnconfirmed()
	return true
}

// ConfirmUnconfirmedIdleTracked is ConfirmUnconfirmedIdle where newly finished turns are settled
// via GoUnderTrackedGate so shutdown waits for them and Stop cancels their context.
func ConfirmUnconfirmedIdleTracked(
	suppressedKey string,
	reached, hasActive, settling bool,
	recover *RecoverGate,
	judging *Judging,
	ctx context.Context,
	sessions []proto.Session,
	sessionBlocked func(proto.Session) bool,
	readTurn func(proto.Session) (endKey string, closed, awaitingAnswer, matchesLedger, lateAbort, read bool, items []proto.Item),
	settleNewTurn func(context.Context, proto.Session),
	clearUnconfirmed func(),
) bool {
	return ConfirmUnconfirmedIdle(suppressedKey, reached, hasActive, sessions, sessionBlocked, readTurn, func(c proto.Session) {
		GoUnderTrackedGate(settling, recover, judging, ctx, "", func(gctx context.Context) { settleNewTurn(gctx, c) })
	}, clearUnconfirmed)
}

// LastSendAfterReview returns the latest delivered-send timestamp from a supervision FollowedUpAt
// (counted only when strictly after the latest review timestamp so task_review writes are excluded)
// and any additional in-flight or unsettled send timestamps.
func LastSendAfterReview(followedUpAt *time.Time, lastReviewAt time.Time, extra ...time.Time) time.Time {
	var latest time.Time
	if followedUpAt != nil && (lastReviewAt.IsZero() || followedUpAt.After(lastReviewAt)) {
		latest = *followedUpAt
	}
	for _, ts := range extra {
		if ts.After(latest) {
			latest = ts
		}
	}
	return latest
}

// CheckCoversResumed reports whether a persisted TodoCheck already judged the round marked by
// resumedAt (both check.at and check.work_since are at or after resumedAt at microsecond storage
// precision). Verdict "done" always covers the round; verdict "not_done" also covers it once the
// task's delivery PRs have merged (deliveryMerged true), so a stale pre-merge not_done check cannot
// leave an archived/stopped round refused forever.
func CheckCoversResumed(resumedAt *time.Time, checkVerdict string, checkAt, checkWorkSince time.Time, deliveryMerged ...bool) bool {
	merged := len(deliveryMerged) > 0 && deliveryMerged[0]
	if resumedAt == nil || (checkVerdict != "done" && !(checkVerdict == "not_done" && merged)) || checkAt.IsZero() || checkWorkSince.IsZero() {
		return false
	}
	mark := resumedAt.UTC().Truncate(time.Microsecond)
	return !checkAt.UTC().Truncate(time.Microsecond).Before(mark) &&
		!checkWorkSince.UTC().Truncate(time.Microsecond).Before(mark)
}

// CheckCoversAt is CheckCoversResumed returning (true, checkAt) when covered and (false, zero)
// otherwise.
func CheckCoversAt(resumedAt *time.Time, hasCheck bool, checkVerdict string, checkAt, checkWorkSince time.Time, deliveryMerged ...bool) (bool, time.Time) {
	if hasCheck && CheckCoversResumed(resumedAt, checkVerdict, checkAt, checkWorkSince, deliveryMerged...) {
		return true, checkAt
	}
	return false, time.Time{}
}

// CanReconcileStoppedResumed reports whether task_review(accepted) may reconcile a stopped task's
// resumed_at marker instead of refusing immediately. A delivered send after resumedAt keeps
// refusal active until a subsequent turn ends after that send.
func CanReconcileStoppedResumed(resumedAt *time.Time, turnStartHeard bool, progressKind string, progressAt, lastSendAt, turnEndedAt time.Time, checkCoversResumed bool) bool {
	if resumedAt == nil {
		return false
	}
	if !lastSendAt.IsZero() && lastSendAt.After(*resumedAt) && !turnEndedAt.After(lastSendAt) {
		return false
	}
	if checkCoversResumed || progressKind == "done" && !progressAt.Before(*resumedAt) {
		return true
	}
	return !turnStartHeard
}

// ShouldFinishOpenForAccept reports whether recoverUnjudgedResumedIn (in forAccept mode) may clear
// a stale resumed_at marker when no native closed turn end is found. It returns false whenever the
// transcript has an open turn or is awaiting an answer, keeping accept refused over in-flight work.
func ShouldFinishOpenForAccept(forAccept, awaitingAnswer bool, items []proto.Item) bool {
	return forAccept && !awaitingAnswer && !transcript.HasOpenTurn(items)
}

// ShouldRejudgeTurn reports whether an existing turn ledger judgment is stale for the current
// resumed/reopened round and must be judged fresh instead of skipped or replayed.
func ShouldRejudgeTurn(judgedAt time.Time, judgedSkip string, runCurrent bool, progressKind string, progressAt time.Time) bool {
	if judgedSkip != "" || !runCurrent {
		return true
	}
	return progressKind == "done" && progressAt.After(judgedAt)
}

// DecideRecoveredTurn chooses the reconciliation action when recoverUnjudgedResumed finds that the
// agent's latest closed turn matches the ledger entry. Interrupted turns without a later done
// report return StoppedResumedKeepRecovered (durable dedup, keeping resumed_at set); deferred
// actions and judge-failure backoffs return StoppedResumedWait (in-memory dedup).
func DecideRecoveredTurn(turnDone, turnInterrupted, deferred, hasJudgeFailures, hasJudged bool, judgedAt time.Time, judgedSkip string, runCurrent bool, turnAt time.Time, progKind string, progAt time.Time, skipEmpty bool) int {
	if !turnDone {
		if progKind == "done" && progAt.After(turnAt) && skipEmpty {
			return StoppedResumedAutoFinish
		}
		if turnInterrupted {
			return StoppedResumedKeepRecovered
		}
		return StoppedResumedClear
	}
	if deferred || hasJudgeFailures {
		return StoppedResumedWait
	}
	if !hasJudged {
		return StoppedResumedResume
	}
	if ShouldRejudgeTurn(judgedAt, judgedSkip, runCurrent, progKind, progAt) && skipEmpty {
		return StoppedResumedRejudge
	}
	return StoppedResumedClear
}

// BriefCompletionRound computes the round id and start timestamp for recording a brief completion
// event. The first completion for baseRound keeps baseRound so calibration matches it; a subsequent
// report_to_supervisor(done) on a newly resumed round (resumedAt strictly after the previous
// completion, or an unconfirmed suppressed round whose report arrived after the previous completion)
// gets a distinct resumed round id so brief.log and completion_reported_at update.
func BriefCompletionRound(baseRound string, baseStart time.Time, prevCompletionAt *time.Time, source string, resumedAt *time.Time, unconfirmedNow ...time.Time) (roundID string, start time.Time, skip bool) {
	if prevCompletionAt == nil {
		return baseRound, baseStart, false
	}
	if source == "report_to_supervisor" {
		if resumedAt != nil && resumedAt.After(*prevCompletionAt) {
			r := resumedAt.UTC()
			return baseRound + "@resumed:" + r.Format(time.RFC3339Nano), r, false
		}
		if len(unconfirmedNow) > 0 && !unconfirmedNow[0].IsZero() && unconfirmedNow[0].After(*prevCompletionAt) {
			r := unconfirmedNow[0].UTC()
			return baseRound + "@resumed:" + r.Format(time.RFC3339Nano), r, false
		}
	}
	return "", time.Time{}, true
}

// BriefCompletionRoundLazy is BriefCompletionRound with a lazy unconfirmed-start check so callers
// only query the turn ledger when a report_to_supervisor(done) arrives with prevCompletionAt != nil
// and resumedAt == nil.
func BriefCompletionRoundLazy(baseRound string, baseStart time.Time, prevCompletionAt *time.Time, source string, resumedAt *time.Time, isUnconfirmed func() bool, now time.Time) (string, time.Time, bool) {
	if prevCompletionAt != nil && source == "report_to_supervisor" && resumedAt == nil && isUnconfirmed != nil && isUnconfirmed() {
		return BriefCompletionRound(baseRound, baseStart, prevCompletionAt, source, nil, now)
	}
	return BriefCompletionRound(baseRound, baseStart, prevCompletionAt, source, resumedAt)
}

// ApplyDeferredRealStart lands a real FromList start after off-queue transcript verification,
// skipping stale/already-heard starts and preserving any settle timer or done report recorded after
// deferAt.
func ApplyDeferredRealStart(deferAt time.Time, skipStart, hasNewerTimer bool, progKind string, progAt time.Time, cancelTimer, clearDone, startWork func()) {
	if skipStart {
		return
	}
	if !hasNewerTimer && cancelTimer != nil {
		cancelTimer()
	}
	if (progKind != "done" || progAt.Before(deferAt)) && clearDone != nil {
		clearDone()
	}
	startWork()
}

// ResumedPrecheckOutcome classifies the initial ledger state in recoverUnjudgedResumed.
const (
	ResumedPrecheckProceed = iota
	ResumedPrecheckSkip
	ResumedPrecheckClearAlreadyJudged
)

// HasActiveWorkingAndDetail combines HasActiveWorkingRow with UnconfirmedAcceptWaitDetail so
// callers can check active working/blocked rows and capture the suppressed refusal detail in one
// pass.
func HasActiveWorkingAndDetail(sessions []proto.Session) (bool, string) {
	return HasActiveWorkingRow(sessions), UnconfirmedAcceptWaitDetail(sessions)
}

// UnconfirmedAcceptWaitDetail builds an accurate wait detail when task_review(accepted) is refused
// solely for a persisted unconfirmed start (resumed_at == nil). It names active or blocked agents
// (including needs_you) directly without claiming "all agents have stopped", and reports an
// unconfirmed start / unreachable node when no agent row looks active.
func UnconfirmedAcceptWaitDetail(sessions []proto.Session) string {
	var parts []string
	for _, c := range sessions {
		label := c.MachineID + " / " + c.Title
		if c.Title == "" {
			label = c.MachineID + " / " + c.SessionID
		}
		switch {
		case c.Status == proto.StatusBlocked || c.State == proto.StateNeedsYou || c.PendingInteractions > 0 ||
			c.Work != nil && c.Work.Phase == proto.WorkBlocked && c.Work.InteractionID != "":
			parts = append(parts, label+" (needs_you)")
		case c.Starting:
			parts = append(parts, label+" (starting)")
		case (c.Status == proto.StatusWorking || c.State == proto.StateWorking) && !IsStandaloneCompactionRow(c.Compaction, c.Status, c.UpdatedAt):
			parts = append(parts, label+" (working)")
		}
	}
	if len(parts) > 0 {
		return "its start is not confirmed yet; agent active or blocked: " + strings.Join(parts, ", ")
	}
	return "its start is not confirmed yet (node not answering or transcript check pending)"
}

// ClassifyResumedPrecheck decides whether recoverUnjudgedResumed should proceed, skip, or clear a
// resumed_at marker already covered by a judged turnDone ledger entry. hasResumed covers both an
// explicit supervision.resumed_at mark and a restarted first round's ledger start (RoundResumed).
func ClassifyResumedPrecheck(loaded, hasResumed, forAccept, recovered, settling, known, hasFailures, hasDeferred, turnDone, hasJudged bool, judgedAt, resumedAt time.Time) int {
	if !loaded || !hasResumed || (!forAccept && recovered) || settling {
		return ResumedPrecheckSkip
	}
	if known && (hasFailures || hasDeferred) {
		return ResumedPrecheckSkip
	}
	if known && turnDone && hasJudged && !judgedAt.Before(resumedAt) {
		return ResumedPrecheckClearAlreadyJudged
	}
	return ResumedPrecheckProceed
}

// AccessStringFlag reads or updates *m[id] under a caller-held lock once loaded is true, calling
// save only when the map changed.
func AccessStringFlag(loaded, write bool, m *map[string]string, id, key string, on bool, save func()) (string, bool) {
	if !loaded {
		return "", false
	}
	if !write {
		k, ok := (*m)[id]
		return k, ok
	}
	if SetStringFlag(m, id, key, on) {
		save()
	}
	return key, on
}

// SameTurnAnchor reports whether two turn-ledger snapshots describe the same turn identity.
func SameTurnAnchor(aKnown, bKnown bool, aKey, bKey, aState, bState string, aAt, bAt time.Time) bool {
	return aKnown == bKnown && aKey == bKey && aState == bState && aAt.Equal(bAt)
}

// PromptSentAfterSettled reports whether progressAt (a prompt send or active progress recorded on
// the session) is strictly after every settled timestamp of the task (turn end, turn judgment,
// latest review/park, latest progress report).
func PromptSentAfterSettled(progressAt time.Time, settled ...time.Time) bool {
	if progressAt.IsZero() {
		return false
	}
	var latest time.Time
	for _, ts := range settled {
		if ts.After(latest) {
			latest = ts
		}
	}
	return progressAt.After(latest)
}

// CandidateSkip decides whether a watchTurn candidate should be skipped based on deferred-action
// hold, in-memory looked dedup, settled-ledger dedup, and retry backoff.
func CandidateSkip(deferredActive, ignoreLooked, lookedMatch, sameSettledRecord, retryWaits, retryStale, retryActive bool) (skip, recordLooked, pruneRetry bool) {
	if deferredActive {
		return true, false, false
	}
	skip = !ignoreLooked && lookedMatch
	if !skip && !ignoreLooked && sameSettledRecord {
		skip, recordLooked = true, true
	}
	if retryWaits && retryStale {
		pruneRetry = true
	} else if retryWaits && retryActive {
		skip = true
	}
	return skip, recordLooked, pruneRetry
}

// GoUnderTrackedGate runs fn in a goroutine admitted by both recover and judging, using a context
// detached from baseCtx's cancellation so it outlasts the caller while still cancelled immediately
// by judging.Stop and awaited by both judging.Wait and recover.Wait.
func GoUnderTrackedGate(busy bool, recover *RecoverGate, judging *Judging, baseCtx context.Context, todo string, fn func(context.Context)) {
	if busy || !recover.Enter() {
		return
	}
	ctx, leave, ok := judging.Track(context.WithoutCancel(baseCtx), todo)
	if !ok {
		recover.Done()
		return
	}
	go func() {
		defer func() {
			leave()
			recover.Done()
		}()
		fn(ctx)
	}()
}

// DeferUnconfirmedListStart checks whether a FromList working edge on an idle supervised task
// might be an older-node idle compaction and defers it without touching the node on the fleet
// queue. It skips deferral when a prompt/progress was recorded after the task settled (intentional
// trade-off: lastProgressAt also advances on observed progress, so active tasks take the normal
// start path) or when neither a judged ledger turn nor a review/done state exists (an unreviewed
// task after a cut-off turn falls through to the normal path with no extra judgment). Otherwise it
// persists the unconfirmed marker synchronously, then runs an off-queue transcript read under
// recover and judging.Track("", so shutdown waits for it and Stop cancels its context without
// marking the task's turn as settling). Stopped services write nothing and leave the marker. If a
// real-start read finds the task still marked while only the ledger anchor moved (e.g. a previous
// round's settlement landed mid-read), it rechecks once against the current anchor rather than
// dropping the start.
func DeferUnconfirmedListStart(
	fromList, hasSup bool,
	heard func() bool,
	turnInfo func() (known, sameSession, settledTurn, promptAfterSettled bool, key, state string, turnAt time.Time),
	shouldCheck bool,
	at, deferAt time.Time,
	markUnconfirmed func(string),
	recover *RecoverGate,
	judging *Judging,
	baseCtx context.Context,
	readItems func(context.Context) ([]proto.Item, bool),
	runLocked func(func()),
	readCurrent func(context.Context) (stillMarked, known, sameSession bool, key, state string, turnAt time.Time),
	onConfirmed func(ctx context.Context, tailKey string),
	realStartState func() (skipStart, hasNewerTimer bool, progKind string, progAt time.Time),
	cancelTimer func(),
	clearDone, startWork func(context.Context),
) bool {
	if !fromList || !hasSup || heard() {
		return false
	}
	aKnown, aSame, settledTurn, promptAfterSettled, aKey, aState, aAt := turnInfo()
	if promptAfterSettled || !ShouldCheckIdleCompactionListEdge(aKnown, aKey != "", settledTurn, shouldCheck, false) {
		return false
	}
	seedKey := ""
	if aKnown && settledTurn && aSame && aKey != "" {
		seedKey = aKey
	}
	markUnconfirmed(seedKey)
	GoUnderTrackedGate(false, recover, judging, baseCtx, "", func(pctx context.Context) {
		for attempt := 0; attempt < 2; attempt++ {
			items, read := readItems(pctx)
			if !read || judging.Stopped() {
				return
			}
			tailKey, match := IsIdleCompactionListEdge(items, at, aKnown && aSame, aKey)
			recheck := false
			runLocked(func() {
				if judging.Stopped() {
					return
				}
				stillMarked, cKnown, cSame, cKey, cState, cAt := readCurrent(pctx)
				if !stillMarked {
					return
				}
				if !SameTurnAnchor(cKnown, aKnown, cKey, aKey, cState, aState, cAt, aAt) {
					if !match && attempt == 0 {
						aKnown, aSame, aKey, aState, aAt, recheck = cKnown, cSame, cKey, cState, cAt, true
					}
					return
				}
				if match {
					if onConfirmed != nil {
						onConfirmed(pctx, tailKey)
					}
					return
				}
				skipStart, hasNewerTimer, progKind, progAt := realStartState()
				ApplyDeferredRealStart(deferAt, skipStart, hasNewerTimer, progKind, progAt, cancelTimer,
					func() {
						if clearDone != nil {
							clearDone(pctx)
						}
					},
					func() { startWork(pctx) })
			})
			if !recheck {
				return
			}
		}
	})
	return true
}

// ShouldCheckIdleCompactionListEdge reports whether a FromList working edge for a task without a
// heard turn start should inspect the transcript tail for an idle compaction notice.
func ShouldCheckIdleCompactionListEdge(known, hasKey, notBefore, shouldMarkResumed, isDonePhase bool) bool {
	return (known && hasKey && notBefore) || shouldMarkResumed || isDonePhase
}

// SetStringFlag sets or removes key in *m, lazily initializing the map when setting, and reports
// whether *m changed.
func SetStringFlag(m *map[string]string, key, val string, on bool) bool {
	if !on {
		if _, ok := (*m)[key]; !ok {
			return false
		}
		delete(*m, key)
		return true
	}
	if *m == nil {
		*m = map[string]string{}
	}
	if prev, ok := (*m)[key]; ok && prev == val {
		return false
	}
	(*m)[key] = val
	return true
}

// TryEnterRecovering claims per-todo single-flight recovery ownership in *m when not busy and
// enter() succeeds.
func TryEnterRecovering(m *map[string]bool, id string, busy bool, enter func() bool) bool {
	if (*m)[id] || busy || !enter() {
		return false
	}
	if *m == nil {
		*m = map[string]bool{}
	}
	(*m)[id] = true
	return true
}

// Outcomes returned by SettleUnconfirmedEnd when settleTurnReporting resolves an unconfirmed
// compaction start edge. Refused and Later match assistant.turnSettle order (refused=0, later=1).
const (
	UnconfirmedSettleRefused = iota
	UnconfirmedSettleLater
	UnconfirmedMissedStart
)

// SettleUnconfirmedEnd decides how settleTurnReporting handles a Working->Idle edge for a task
// with an unconfirmed compaction start mark, returning the outcome along with the transcript read.
func SettleUnconfirmedEnd(uKey string, settling bool, readTurn func() (endKey string, closed, awaitingAnswer, matchesLedger, lateAbort, read bool, items []proto.Item), clearUnconfirmed func()) (int, []proto.Item, bool) {
	if settling {
		return UnconfirmedSettleLater, nil, false
	}
	endKey, closed, awaitingAnswer, matchesLedger, lateAbort, read, items := readTurn()
	if !read {
		return UnconfirmedSettleLater, nil, false
	}
	switch ClassifyUnconfirmedEnd(uKey, endKey, closed, awaitingAnswer, matchesLedger, items) {
	case UnconfirmedStillOpen:
		return UnconfirmedSettleLater, items, true
	case UnconfirmedIdleCompaction:
		clearUnconfirmed()
		return UnconfirmedSettleLater, items, true
	default:
		if lateAbort {
			clearUnconfirmed()
			return UnconfirmedSettleRefused, items, true
		}
		return UnconfirmedMissedStart, items, true
	}
}

// HandleRecoveredSettleTaken decides the follow-up action after settleTurn returned
// RecoveredSettleTaken during resumed-round recovery.
func HandleRecoveredSettleTaken(sameResumed, matchesDoneUnjudged, forAccept bool, resume, finishAccept func()) {
	if !sameResumed {
		return
	}
	if matchesDoneUnjudged {
		resume()
	} else if forAccept {
		finishAccept()
	}
}

// RunLocked runs fn while holding mu.
func RunLocked(mu sync.Locker, fn func()) {
	mu.Lock()
	defer mu.Unlock()
	fn()
}

// GoUnderGate runs fn in a goroutine guarded by enter/done when not busy and enter succeeds.
func GoUnderGate(busy bool, enter func() bool, done, fn func()) {
	if busy || !enter() {
		return
	}
	go func() {
		defer done()
		fn()
	}()
}

// RunRecovering runs fn under per-todo single-flight recovery ownership when not already
// recovering or busy and enter() succeeds.
func RunRecovering(mu sync.Locker, m *map[string]bool, id string, busy func() bool, enter func() bool, done func(), fn func()) {
	entered := false
	RunLocked(mu, func() { entered = TryEnterRecovering(m, id, busy(), enter) })
	if !entered {
		return
	}
	defer func() { RunLocked(mu, func() { delete(*m, id) }); done() }()
	fn()
}

// SaveMapEntry locks mu and inserts k -> v into *m, initializing *m lazily when nil.
func SaveMapEntry[K comparable, V any](mu sync.Locker, m *map[K]V, k K, v V) {
	RunLocked(mu, func() { SetMapEntry(m, k, v) })
}

// SetMapEntry inserts k -> v into *m, initializing *m lazily when nil.
func SetMapEntry[K comparable, V any](m *map[K]V, k K, v V) {
	if *m == nil {
		*m = map[K]V{}
	}
	(*m)[k] = v
}

// WatchNeedsResumedOrUnconfirmed reports whether watchTurn should schedule a recovery pass for a
// task that either has a persisted unconfirmed compaction start or an unrecovered resumed_at round.
func WatchNeedsResumedOrUnconfirmed(allFresh, hasLast, settling, hasUnconf, hasResumed, recovered, retryHold, lookedSame, hasFailures, hasDeferred bool) bool {
	if !allFresh || !hasLast || settling || retryHold {
		return false
	}
	if hasUnconf {
		return true
	}
	return hasResumed && !recovered && !lookedSame && !hasFailures && !hasDeferred
}

// SaveTimeFlag locks mu, checks loaded, sets key to at when changed, and invokes save.
func SaveTimeFlag(mu sync.Locker, m *map[string]time.Time, key string, at time.Time, loaded func() bool, save func()) {
	RunLocked(mu, func() {
		if loaded() && SetTimeFlag(m, key, at) {
			save()
		}
	})
}

// SetTimeFlag sets key in *m to at if not already equal, lazily initializing the map, and reports
// whether *m changed.
func SetTimeFlag(m *map[string]time.Time, key string, at time.Time) bool {
	if (*m)[key].Equal(at) {
		return false
	}
	if *m == nil {
		*m = map[string]time.Time{}
	}
	(*m)[key] = at
	return true
}

// CheckStaleAccept runs the stale-accept guard for task_review(accepted): when a task has a
// resumed round or a persisted unconfirmed compaction list edge, it refuses while any active
// non-compaction agent row is working or blocked, verifies an unconfirmed edge against its
// transcript before clearing it (failing closed if unreachable, open, or newly finished), and
// optionally reconciles stopped unjudged resumed rounds when allowReconcile is true.
func CheckStaleAccept(hasResumed, suppressedWork, allowReconcile bool, activeWorking, confirmIdle func() bool, workingErr, refusal func() error, reconcile func()) error {
	if !hasResumed && !suppressedWork {
		return nil
	}
	if activeWorking() {
		return workingErr()
	}
	if suppressedWork && !confirmIdle() {
		return workingErr()
	}
	if !hasResumed {
		return nil
	}
	if err := refusal(); err == nil {
		return nil
	}
	if allowReconcile && reconcile != nil {
		reconcile()
	}
	return refusal()
}

// FinishStoppedResumed attempts one completion judgment for a post-resume done report when
// eligible (unless a persisted done check already covers resumedAt), then clears stale resumed_at
// if no judgment is settling, failed, or deferred and the work timestamp is still current.
func FinishStoppedResumed(resumedAt time.Time, progKind string, progAt time.Time, skipEmpty, checkCoversResumed bool, settling, stillSameResumed, canClear func() bool, autoFinish, clearResumed func()) {
	if !checkCoversResumed && progKind == "done" && !progAt.Before(resumedAt) && skipEmpty && !settling() {
		autoFinish()
		if !stillSameResumed() {
			return
		}
	}
	if !settling() && canClear() {
		clearResumed()
	}
}

// ApplyRecoveredTurnAction dispatches the DecideRecoveredTurn outcome to its host callbacks.
func ApplyRecoveredTurnAction(action int, markLooked, markRecovered, clearResumed, autoFinish, discardJudgment, resume func()) {
	switch action {
	case StoppedResumedWait:
		markLooked()
	case StoppedResumedKeepRecovered:
		markRecovered()
	case StoppedResumedClear:
		clearResumed()
		markRecovered()
	case StoppedResumedAutoFinish:
		markRecovered()
		autoFinish()
	case StoppedResumedRejudge:
		discardJudgment()
		markRecovered()
		resume()
	case StoppedResumedResume:
		markRecovered()
		resume()
	}
}

// HandleMatchedRecoveredTurn combines DecideRecoveredTurn and ApplyRecoveredTurnAction for a
// ledger-matched closed turn during resumed-round recovery.
func HandleMatchedRecoveredTurn(turnDone, turnInterrupted, deferred, hasJudgeFailures, hasJudged bool, judgedAt time.Time, judgedSkip string, runCurrent bool, turnAt time.Time, progKind string, progAt time.Time, skipEmpty bool, markLooked, markRecovered, clearResumed, autoFinish, discardJudgment, resume func()) {
	act := DecideRecoveredTurn(turnDone, turnInterrupted, deferred, hasJudgeFailures, hasJudged, judgedAt, judgedSkip, runCurrent, turnAt, progKind, progAt, skipEmpty)
	ApplyRecoveredTurnAction(act, markLooked, markRecovered, clearResumed, autoFinish, discardJudgment, resume)
}

// RecoveredSettleOutcome describes the result of settleTurn during resumed-round recovery, matching
// assistant.turnSettle order (refused=0, later=1, held=2, taken=3).
const (
	RecoveredSettleRefused = iota
	RecoveredSettleLater
	RecoveredSettleHeld
	RecoveredSettleTaken
)

// DispatchRecoveredTurn orchestrates the transcript-based recovery branches for an unjudged
// resumed round once all agents are settled and the target transcript has been read.
func DispatchRecoveredTurn(
	forAccept, closed, awaitingAnswer, interruptedItems, provenStopped, matchesLedger, ledgerInterrupted, needsNativeEmit, checkCovered bool,
	items []proto.Item,
	finishOpenAccept, markLooked, markRecovered, emitNative, settleInterrupted, decideMatched func(),
	settleTurn func() int,
	clearResumed, recordRetry, afterSettleTaken func(),
) {
	if forAccept && checkCovered && !awaitingAnswer && !transcript.HasOpenTurn(items) {
		clearResumed()
		markRecovered()
		return
	}
	if !closed || awaitingAnswer {
		if ShouldFinishOpenForAccept(forAccept, awaitingAnswer, items) {
			finishOpenAccept()
		} else {
			markLooked()
		}
		return
	}
	if interruptedItems {
		if matchesLedger && ledgerInterrupted {
			if needsNativeEmit {
				emitNative()
			}
			markRecovered()
			return
		}
		if !provenStopped {
			settleInterrupted()
			markRecovered()
			return
		}
		markLooked()
		return
	}
	if matchesLedger {
		if ledgerInterrupted && needsNativeEmit {
			emitNative()
		}
		decideMatched()
		return
	}
	switch settleTurn() {
	case RecoveredSettleRefused:
		// A stopped turn refused by settleTurn (already handled or not eligible) cannot advance further;
		// clear resumed_at so task_review(accepted) is not refused forever.
		clearResumed()
		markRecovered()
	case RecoveredSettleLater:
		recordRetry()
	case RecoveredSettleHeld:
		markLooked()
	default:
		markRecovered()
		afterSettleTaken()
	}
}

// InterruptedSinceResumed reports whether a turnInterrupted ledger entry blocks accept reconciliation
// (interrupted at or after resumedAt-1s with no later done report).
func InterruptedSinceResumed(known, interrupted bool, turnAt, resumedAt time.Time, progKind string, progAt time.Time) bool {
	return known && interrupted && !turnAt.Before(resumedAt.Add(-time.Second)) && !(progKind == "done" && progAt.After(turnAt))
}

// ReconcileStoppedResumed evaluates all stop/send/interrupt guards for task_review(accepted) and
// runs finish when no active unsuperseded agents remain or recover when stopped agents exist.
// reachAgents is evaluated lazily only after every guard passes.
func ReconcileStoppedResumed(resumedAt time.Time, progKind string, progAt time.Time, known, turnDone, turnInterrupted bool, turnAt time.Time, heard, settling, timer, queued, startOnWay, checkCoversResumed bool, checkAt time.Time, followedUpAt *time.Time, lastRev time.Time, extraSends []time.Time, reachAgents func() (hasActive, reached bool), finish, recover func()) {
	if InterruptedSinceResumed(known, turnInterrupted, turnAt, resumedAt, progKind, progAt) || settling || timer || queued || startOnWay {
		return
	}
	var turnEndedAt time.Time
	if known && turnDone {
		turnEndedAt = turnAt
	}
	if checkCoversResumed && checkAt.After(turnEndedAt) {
		turnEndedAt = checkAt
	}
	if !CanReconcileStoppedResumed(&resumedAt, heard, progKind, progAt, LastSendAfterReview(followedUpAt, lastRev, extraSends...), turnEndedAt, checkCoversResumed) {
		return
	}
	hasActive, reached := reachAgents()
	if !reached {
		return
	}
	if !hasActive {
		finish()
		return
	}
	recover()
}
