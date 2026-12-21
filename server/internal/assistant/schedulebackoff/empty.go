package schedulebackoff

import "time"

const (
	// EmptyAnswerCap is how many consecutive empty model answers pause automatic dispatch (#26235). The first ones keep
	// the existing bounded retry and back off exponentially (Delay); at the cap the task waits for EmptyAnswerCooldown.
	// A Run now, switching it back on, or a change of what it runs (FailEmpty's recorded input) still releases it early.
	EmptyAnswerCap = 3
	// EmptyAnswerCooldown bounds the pause at EmptyAnswerCap. The next eligible scheduled run starts a fresh streak.
	EmptyAnswerCooldown = time.Hour
)

// FailEmpty extends a task's persisted streak of consecutive empty-answer failures (pointers to the root Task's
// fields, so the counters live in the assistant.tasks settings document and survive hub restarts and run generations)
// with one more empty answer for a task whose current input fingerprint is input. Below the cap it arms the existing
// exponential backoff; at the cap it arms a one-hour cooldown. recorded is the fingerprint the streak was counted
// against: a streak of other input starts over at one. It reports whether the streak reached EmptyAnswerCap. It is
// separate from the deterministic configuration/auth backoff (Advance, Apply) and never touches it. The caller holds
// the schedule lock.
func FailEmpty(fails *int, until *time.Time, recorded *string, input string, now time.Time) bool {
	if *recorded != input {
		*fails = 0
	}
	*fails++
	*recorded = input
	if *fails >= EmptyAnswerCap {
		*until = now.UTC().Add(EmptyAnswerCooldown)
	} else {
		*until = now.UTC().Add(Delay(*fails))
	}
	return *fails >= EmptyAnswerCap
}

// ResetEmpty clears the streak after a real success, owner recovery, or an expired cap when the next run is admitted.
func ResetEmpty(fails *int, until *time.Time, recorded *string) {
	*fails = 0
	*until = time.Time{}
	*recorded = ""
}

// EmptyHold is how a persisted streak holds a task back at now, given the task's current input fingerprint: capped
// during EmptyAnswerCooldown, backoff when an earlier failure still waits for until. A streak recorded against other
// input holds nothing.
func EmptyHold(fails int, until time.Time, recorded, input string, now time.Time) (capped, backoff bool) {
	if fails <= 0 || recorded != input {
		return false, false
	}
	if fails >= EmptyAnswerCap {
		return Active(until, now), false
	}
	return false, Active(until, now)
}
