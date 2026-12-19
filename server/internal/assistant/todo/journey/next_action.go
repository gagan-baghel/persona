package journey

import (
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// nextAction applies the Orca priority to open work: recipient/expiry, verification, decision, blocker, recheck,
// recorded wait or observed running, then start/plan. Terminal state suppresses stale open-only observations.
// Current live work outranks a persisted wait; an old unreleased link alone never does.
func nextAction(in Input, runs assistantwire.TodoJourneyRunCounts) assistantwire.TodoJourneyNextAction {
	t, now := in.Todo, in.Now
	open := t.CancelledAt.IsZero() && (t.DoneAt.IsZero() || strings.TrimSpace(string(t.StartError)) != "")
	if open && t.LifecycleState == "recipient_invalid" {
		return action(assistantwire.TodoJourneyActionRecipientInvalid, assistantwire.TodoJourneyReasonRecipientInvalid,
			assistantwire.TodoJourneyTargetDecision, firstTime(t.LastReviewedAt, t.UpdatedAt, t.CreatedAt), now, "")
	}
	if open && (t.LifecycleState == "expired" || !now.IsZero() && !t.ExpiresAt.IsZero() && !now.Before(t.ExpiresAt)) {
		return action(assistantwire.TodoJourneyActionExpired, assistantwire.TodoJourneyReasonExpired,
			assistantwire.TodoJourneyTargetDecision, firstTime(t.ExpiresAt, t.LastReviewedAt, t.UpdatedAt, t.CreatedAt), now, "")
	}
	sv, review := t.Supervision, latestReview(t.Supervision)
	if open && sv != nil && (sv.State == "user_check" || sv.State == "accepted") && review != nil && review.Verdict == "accepted" && review.UserCheck {
		return action(assistantwire.TodoJourneyActionVerifyWork, assistantwire.TodoJourneyReasonUserCheck,
			assistantwire.TodoJourneyTargetVerification, firstTime(review.At, sv.UpdatedAt), now, "")
	}
	reviewWaiting := sv != nil && sv.State == "needs_user" && review != nil && review.Verdict == "needs_user" && review.RecheckAt.IsZero() && review.RestateAt.IsZero()
	if open && (in.AskWaiting || reviewWaiting) {
		since := in.AskAskedAt
		ref := ""
		if reviewWaiting {
			since = firstTime(since, review.At, sv.UpdatedAt)
			ref = review.Decided
		}
		return action(assistantwire.TodoJourneyActionAnswerDecision, assistantwire.TodoJourneyReasonDecision,
			assistantwire.TodoJourneyTargetDecision, since, now, ref)
	}
	if open {
		if blocker, ok := earliestActiveBlocker(in.Blockers); ok {
			return action(assistantwire.TodoJourneyActionUnblock, assistantwire.TodoJourneyReasonBlocker,
				assistantwire.TodoJourneyTargetBlockers, firstTime(blocker.CreatedAt, blocker.UpdatedAt), now, string(blocker.ID))
		}
	}
	recheckAt := time.Time{}
	if open && review != nil && review.Verdict == "needs_user" {
		recheckAt = firstTime(review.RecheckAt, review.RestateAt)
	}
	if open && (t.LifecycleState == "needs_recheck" || !recheckAt.IsZero()) {
		return action(assistantwire.TodoJourneyActionRecheckStale, assistantwire.TodoJourneyReasonNeedsRecheck,
			assistantwire.TodoJourneyTargetDecision, firstTime(recheckAt, t.LastReviewedAt, t.ReviewAt, t.UpdatedAt, t.CreatedAt), now, "")
	}
	if open && runs.Active == 0 {
		if wait, since, reason, ok := recordedWait(t); ok {
			out := action(assistantwire.TodoJourneyActionReviewWait, reason, assistantwire.TodoJourneyTargetWait, since, now, "")
			out.Wait = &wait
			return out
		}
	}
	if open && runs.Active > 0 {
		var links []time.Time
		for _, agent := range t.Agents {
			if agent.ObservedActive && agent.ReleasedAt.IsZero() && agent.DismissedAt.IsZero() && strings.TrimSpace(string(agent.StartError)) == "" {
				links = append(links, agent.LinkedAt)
			}
		}
		slices.SortFunc(links, time.Time.Compare)
		return action(assistantwire.TodoJourneyActionMonitorRunning, assistantwire.TodoJourneyReasonRunning,
			assistantwire.TodoJourneyTargetAgents, firstTime(links...), now, "")
	}
	if open {
		reason := assistantwire.TodoJourneyReasonOpenIdle
		if strings.TrimSpace(string(t.StartError)) != "" {
			reason = assistantwire.TodoJourneyReasonStartFailed
		} else if len(in.Queue) > 0 {
			reason = assistantwire.TodoJourneyReasonQueued
		}
		return action(assistantwire.TodoJourneyActionStartOrPlan, reason, assistantwire.TodoJourneyTargetPlan,
			firstTime(t.UpdatedAt, t.CreatedAt), now, "")
	}
	since, reason := firstTime(t.DoneAt, t.CancelledAt, t.UpdatedAt, t.CreatedAt), assistantwire.TodoJourneyReasonCompleted
	if !t.CancelledAt.IsZero() || t.DoneBy == "cancelled" {
		since, reason = firstTime(t.CancelledAt, t.DoneAt, t.UpdatedAt), assistantwire.TodoJourneyReasonCancelled
	}
	return action(assistantwire.TodoJourneyActionClosed, reason, assistantwire.TodoJourneyTargetNone, since, now, "")
}

// recordedWait reads only current persisted wait facts. WakeAt is the supervisor/runtime wake already recorded;
// no synthetic timer or waiting start is invented when the snapshot lacks one.
func recordedWait(t Todo) (assistantwire.TodoJourneyWaitDetails, time.Time, assistantwire.TodoJourneyReason, bool) {
	sv, review := t.Supervision, latestReview(t.Supervision)
	if sv != nil && sv.State == "parked" {
		details := assistantwire.TodoJourneyWaitDetails{}
		if review != nil && review.Verdict == "parked" {
			details.Reason = strings.TrimSpace(review.Reason)
			details.WakeAt, details.Until = review.Until, review.Until
		}
		if parked := sv.Parked; parked != nil {
			if reason := strings.TrimSpace(parked.Reason); reason != "" {
				details.Reason = reason
			}
			wake := firstTime(parked.Until, details.WakeAt)
			details.WakeAt, details.Until = wake, wake
		}
		return details, firstTime(reviewTime(review), sv.UpdatedAt, t.UpdatedAt, t.CreatedAt), assistantwire.TodoJourneyReasonParked, true
	}
	if t.Phase == assistantwire.TaskPhaseWaiting {
		details := assistantwire.TodoJourneyWaitDetails{Target: strings.TrimSpace(t.WaitingOn)}
		if wait := t.WaitState; wait != nil {
			details.Reason = strings.TrimSpace(wait.Reason)
			if target := strings.TrimSpace(wait.Target.Summary); target != "" {
				details.Target = target
			} else if target := strings.TrimSpace(wait.Target.Ref); target != "" {
				details.Target = target
			}
			details.WakeAt, details.Until = wait.Until, wait.Until
		}
		return details, firstTime(t.UpdatedAt, t.CreatedAt), assistantwire.TodoJourneyReasonWaiting, true
	}
	if strings.TrimSpace(string(t.WaitingKind)) != "" || strings.TrimSpace(t.WaitingOn) != "" {
		return assistantwire.TodoJourneyWaitDetails{Target: strings.TrimSpace(t.WaitingOn)},
			firstTime(t.UpdatedAt, t.CreatedAt), assistantwire.TodoJourneyReasonWaiting, true
	}
	return assistantwire.TodoJourneyWaitDetails{}, time.Time{}, assistantwire.TodoJourneyReasonOpenIdle, false
}

func reviewTime(review *Review) time.Time {
	if review == nil || review.Verdict != "parked" {
		return time.Time{}
	}
	return review.At
}
