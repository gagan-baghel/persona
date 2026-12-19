package roundbind

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

const (
	StoppedResumedWait = iota
	StoppedResumedClear
	StoppedResumedResume
	StoppedResumedRejudge
	StoppedResumedAutoFinish
)

// ResetReopenedSupervisionState reports whether reopening an open todo should clear a prior
// user_check, accepted, or cancelled supervision state back to active work.
func ResetReopenedSupervisionState(state string, done bool, reopenedAt *time.Time, reviewedAt time.Time, reopened bool) bool {
	if done || reopenedAt == nil {
		return false
	}
	switch state {
	case "user_check":
		return reviewedAt.Before(*reopenedAt)
	case "accepted", "cancelled":
		return reopened || !reviewedAt.After(*reopenedAt)
	default:
		return false
	}
}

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

// IsIdleCompactionListEdge reports whether a session-list working edge on an idle supervised task
// corresponds solely to a trailing compaction notice after an already-closed turn.
func IsIdleCompactionListEdge(items []proto.Item, rev int64, at time.Time, hasTurn bool, turnKey string, turnRev int64) bool {
	key, noticeAt, ok := transcript.CompactionTailNoticeAt(items)
	if !ok {
		return false
	}
	if hasTurn && turnKey == key && rev > 0 && rev != turnRev {
		return true
	}
	return !noticeAt.IsZero() && (at.IsZero() || !noticeAt.Before(at.Add(-30*time.Second)))
}

// CanReconcileStoppedResumed reports whether task_review(accepted) may reconcile a stopped task's
// resumed_at marker instead of refusing immediately.
func CanReconcileStoppedResumed(resumedAt *time.Time, turnStartHeard bool, progressKind string, progressAt time.Time) bool {
	if resumedAt == nil {
		return false
	}
	if progressKind == "done" && !progressAt.Before(*resumedAt) {
		return true
	}
	return !turnStartHeard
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
// agent's latest closed turn matches the ledger entry.
func DecideRecoveredTurn(turnDone, turnInterrupted, deferred, hasJudgeFailures, hasJudged bool, judgedAt time.Time, judgedSkip string, runCurrent bool, turnAt time.Time, progKind string, progAt time.Time, skipEmpty bool) int {
	if !turnDone {
		if progKind == "done" && progAt.After(turnAt) && skipEmpty {
			return StoppedResumedAutoFinish
		}
		if turnInterrupted {
			return StoppedResumedWait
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
// completion) gets a distinct resumed round id so brief.log and completion_reported_at update.
func BriefCompletionRound(baseRound string, baseStart time.Time, prevCompletionAt *time.Time, source string, resumedAt *time.Time) (roundID string, start time.Time, skip bool) {
	if prevCompletionAt == nil {
		return baseRound, baseStart, false
	}
	if source == "report_to_supervisor" && resumedAt != nil && resumedAt.After(*prevCompletionAt) {
		r := resumedAt.UTC()
		return baseRound + "@resumed:" + r.Format(time.RFC3339Nano), r, false
	}
	return "", time.Time{}, true
}
