package ownerwait

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Stronger states that are already an owner wait and must not be overwritten by a card-bound ask_user wait.
func StrongerState(state string) bool {
	return state == StateUserCheck || state == StatePendingReview || state == StateNeedsUser
}

// RegisterDecision reports whether a task-bound ask_user card may become the task's owner wait. A stronger
// user_check/pending_review/needs_user state or an existing wait (including a judge-owned one without a card) wins
// rather than being silently replaced. It returns the work timestamp to store: the supervision's last write when set,
// else now, mirroring the original registration.
func RegisterDecision(hasExistingWait bool, state string, updatedAt, now time.Time, interactionID string) (time.Time, bool) {
	if interactionID == "" || hasExistingWait || StrongerState(state) {
		return time.Time{}, false
	}
	if !updatedAt.IsZero() {
		return updatedAt, true
	}
	return now, true
}

// ClipReason normalizes the wait reason to one clipped line.
func ClipReason(reason string) string { return textfmt.Clip(textfmt.OneLine(reason), 200) }

// MatchesAnswer reports whether an answered card is the exact one bound by interactionID and therefore clears the
// wait. Dismissals, cancels and empty/failed resolutions do not clear it (the card may be re-asked or expire into a
// to-do), and a different card never clears this wait.
func MatchesAnswer(boundInteractionID string, ix proto.Interaction, r proto.Resolution) bool {
	if boundInteractionID == "" || ix.ToolName != "ask_user" || ix.ID == "" || boundInteractionID != ix.ID {
		return false
	}
	return !r.Dismiss && !r.Cancel && len(r.Answers) > 0
}

// LiveCardAwaits reports whether a session already has a live owner card (ask_user/approval) or native needs-you
// state. That card is the wait itself, so the 15-minute supervisor follow-up must not re-nag while it is pending.
func LiveCardAwaits(c proto.Session) bool {
	return c.State == proto.StateNeedsYou || c.PendingInteractions > 0
}

// SuppressesRoutine reports whether a review state is an owner-wait state that can suppress queued routine delivery.
// Callers gating individual routine signals should use SuppressesRoutineSignal: pending_review suppresses only stalled
// nudges (#32074), while stronger waits (user_check, parked, needs_user) suppress every routine signal.
func SuppressesRoutine(state string) bool {
	switch state {
	case StateUserCheck, StatePendingReview, VerdictParked, StateNeedsUser:
		return true
	default:
		return false
	}
}

// SuppressesRoutineSignal reports whether a review state suppresses a queued routine signal. pending_review suppresses
// only stalled nudges (#32074) so recovery and liveness signals still deliver; stronger owner-wait states (user_check,
// parked, needs_user) suppress every routine signal.
func SuppressesRoutineSignal(state string, stalled bool) bool {
	if state == StatePendingReview {
		return stalled
	}
	return SuppressesRoutine(state)
}

// FreshCheckWork reports the #22485 backstop states: once the owner is verifying an accepted result
// (user_check) or a review is pending, a later fresh assignment that has gone quiet still leaves stopped
// work the supervisor must wake for, even if the worker never phrased a decision request. Parked and
// needs_user are excluded: those waits already belong to the owner/Agent yield path.
func FreshCheckWork(state string) bool {
	return state == StateUserCheck || state == StatePendingReview
}

// FreshCheckFollowUpReminds is the exact decision the root follow-up gate makes for the fresh-work branch:
// the task is in a #22485 backstop state AND the session has no live owner card. A live ask_user/approval
// card or native needs-you state is the wait itself and is the one exception that keeps the backstop silent.
func FreshCheckFollowUpReminds(state string, c proto.Session) bool {
	return FreshCheckWork(state) && !LiveCardAwaits(c)
}

// CardAnswerWakeKey is the durable signal key raised when the bound card is answered.
func CardAnswerWakeKey(interactionID string) string {
	return "ask-answer@" + strings.TrimSpace(interactionID)
}
