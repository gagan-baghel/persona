package parkwatch

import "time"

// ContinuationEndsPark reports whether an Agent link bound strictly after the current park's
// review was recorded replaces the parked worker. task_plan(continues=...) releases the old Agent
// and starts a replacement bound to the same to-do; the takeover itself ends the park even when the
// park carried a command watch that an ordinary turn start keeps (an explicit supervisor park with
// an external watch condition must not be silently cleared by a reply alone). Links stamped at or
// before the park belong to the park's own worker or to a task that merely registered a
// covered-by park while its agents stayed bound, so they do not end it.
func ContinuationEndsPark(parkAt time.Time, linkedAfterPark []time.Time) bool {
	if parkAt.IsZero() {
		return false
	}
	for _, linkedAt := range linkedAfterPark {
		if linkedAt.After(parkAt) {
			return true
		}
	}
	return false
}

// EndedParkState is the supervision state a park takes once a replacement Agent round ends it:
// the same transition an ordinary agent turn performs (taskapp.ApplySupervisedWorking clears
// parked and leaves rework while a rework round is open). The literal states match the assistant
// root package's review verdicts; parkwatch stays below it and holds no Service dependency.
func EndedParkState(round int) string {
	if round > 0 {
		return "rework"
	}
	return ""
}
