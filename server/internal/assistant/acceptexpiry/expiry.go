// Package acceptexpiry says when a closed task's owner round stops waiting (assistant/acceptance.go, acceptAskEnded):
// under the autonomous orchestration tier (assistant.orchestration_policy == autonomous), a "Please verify" or a
// conclusion that only tells, still unanswered once its task has been closed (by its review or the hub's auto-judge)
// for Window, retires instead of waiting in the owner's lists, the briefing and the snapshot for good. Under guided or
// any other policy, closed tasks' rounds never retire here so default behavior stays unchanged. An open task's round,
// so a personal verification (user_check) and any decision still waiting, never retires here: only a task's close
// starts the clock.
//
//persona:layer library
package acceptexpiry

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistant/settings"
)

// Window is how long a closed task's round keeps waiting for the owner under autonomous orchestration, from the later
// of its ask and the close: a week, as the task's completion report is only made within 7 days of its close.
const Window = 7 * 24 * time.Hour

// Retired reports whether a round asked at asked, on a task closed at closed, has waited past Window at now under
// policy. Only the opt-in autonomous tier retires closed tasks' rounds; guided, empty and any other policy always
// return false. A zero asked (a claim still going out) or closed (the task is open) never retires.
func Retired(policy string, asked, closed, now time.Time) bool {
	if !settings.IsAutonomousOrchestration(policy) || asked.IsZero() || closed.IsZero() {
		return false
	}
	from := closed
	if asked.After(closed) {
		from = asked
	}
	return now.Sub(from) > Window
}

// CardlessReview retires a historical informational round without recording
// an owner answer. A delivered card and an open decision retain their rules.
func CardlessReview(noCard, reviewed bool, message string, asked, closed, now time.Time) bool {
	return noCard && reviewed && message == "" && !asked.IsZero() && !closed.IsZero() && now.Sub(asked) > Window && now.Sub(closed) > Window
}
