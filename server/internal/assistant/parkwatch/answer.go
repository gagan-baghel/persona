package parkwatch

import "fmt"

// Repark limits: a task parked again with no agent turn in between is refused past the ordinary ceiling; the
// model-led orchestration gets a larger hard safety ceiling.
const (
	MaxReparks         = 3
	MaxReparksModelLed = 10
)

// ReparkLimit is the consecutive-park ceiling for the active orchestration policy.
func ReparkLimit(modelLed bool) int {
	if modelLed {
		return MaxReparksModelLed
	}
	return MaxReparks
}

// EntryBudget is the count/remaining budget a parked_due entry reports for one park review. Fingerprinted waits count
// readings (the second reading warns, the third is refused); reminder-only waits always show one remaining slot.
func EntryBudget(parks, readingCount int, reminderOnly bool, reparkLimit int) (count, left int) {
	count = max(1, parks)
	left = max(0, 1+reparkLimit-count)
	if readingCount > 0 {
		count = max(1, readingCount)
		left = max(0, 2-readingCount)
		if reminderOnly {
			left = 1 // the prompt's remaining-budget hint must not imply refusal
		}
	}
	return count, left
}

// SuggestWatchAdvice mirrors the root admission guidance: an external-event wait that is not a scheduled recheck and
// carries neither a command watch nor a linked owner interaction may be told to add evidence.watch.
func SuggestWatchAdvice(waitingOn string, scheduledRecheck, evidenceNil, hasWatchSpec, hasInteractionID bool) bool {
	return waitingOn == "external_event" && !scheduledRecheck &&
		(evidenceNil || !hasWatchSpec && !hasInteractionID)
}

// ParkedAnswer renders task_review's guided answer for a parked task under the active orchestration policy. All
// projection values are passed as primitives so this library package needs no exported record type.
func ParkedAnswer(id, untilText, waitingOn string, count, reparkLimit int, hasInteraction, evidenceKindWatch,
	scheduledRecheck, evidenceNil, hasWatchSpec, hasInteractionID bool, scheduleHint string,
	waitReadingCount int, reminderOnly bool, progressWarning string) string {
	owner := ""
	if waitingOn == "owner_priority" {
		owner = " The user's daily digest lists it as parked, waiting for their priority call, with your reason; it is not in their Needs you."
	}
	decided := ""
	if waitingOn == "owner_priority" || waitingOn == "someone_else" {
		decided = " A decision the user records on the task (an answered card, a reply in its topic, one written in the apps) ends " +
			"it too, and a supervision message brings you the decision."
	}
	left := 1 + reparkLimit - count
	asked := "the user is not asked"
	if hasInteraction {
		asked = "no new request is created: the existing linked owner request remains actionable"
	}
	activity := "Its agent starting a turn ends the parking (anything sent to it does that, so tell it what it needs before you park, not after)."
	if evidenceKindWatch {
		activity = "Agent replies do not satisfy the watched condition; the command watch continues until its condition, stop, deadline or a new review."
	}
	watchHint := ""
	switch {
	case SuggestWatchAdvice(waitingOn, scheduledRecheck, evidenceNil, hasWatchSpec, hasInteractionID):
		watchHint = " If the status is queryable, add evidence.watch to wake you as soon as a change is detected."
	case scheduleHint != "":
		watchHint = scheduleHint
	}
	again := fmt.Sprintf("It can be parked again %d more time(s) with no agent turn in between.", left)
	if left <= 0 {
		again = "It cannot be parked again unless its agent works in between: next time, decide or close it."
	}
	if waitReadingCount > 0 {
		again = fmt.Sprintf("Unchanged wait readings are counted across Agent turns (%d reading(s)).", waitReadingCount)
		if reminderOnly {
			again += " This external event wait is reminder-only; no hard re-park limit applies."
		} else {
			again += " The second identical reading requires a different reason; the third is refused: use needs_user to choose Change approach / Keep waiting."
		}
		again += progressWarning
	}
	return fmt.Sprintf("Task %s is parked until %s (waiting_on %s; parked %d time(s) in a row). It stays open; %s, and "+
		"no stalled, idle, orphaned or overdue signal is raised for it meanwhile.%s At that time a supervision message (parked_due) brings it "+
		"back to you: decide, park it again with a new reason, or close it. %s%s %s", id, untilText, waitingOn,
		count, asked, owner, activity, decided, again) + watchHint
}
