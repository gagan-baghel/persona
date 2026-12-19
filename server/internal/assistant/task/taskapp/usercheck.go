package taskapp

import "time"

// UserCheckState is the supervision ledger state in which an accepted review
// still waits for the owner's personal verification (the To verify card).
const UserCheckState = "user_check"

// ScopeChangeReopensVerification reports whether a committed scope change must
// supersede the current personal-verification round (#28527). A criteria or
// contract change always invalidates the reviewed work; on a user_check task any
// committed change (estimate, title or change note included) is new work and
// reopens the round, whereas the old rule only reopened when done_when changed.
// Callers only reach this after applyScope has proved at least one field changed.
func ScopeChangeReopensVerification(effectiveState string, criteriaChanged, contractChanged bool) bool {
	return criteriaChanged || contractChanged || effectiveState == UserCheckState
}

// RestartWorkTime returns the timestamp stamped on a reopened work round when a
// user_check verification is superseded by new work. It is strictly after every
// anchor of the round being superseded (the ledger update, the last review and
// the ask), so the stale Pass is ordered before the new round even when the
// writes land in the same microsecond.
func RestartWorkTime(now time.Time, anchors ...time.Time) time.Time {
	restart := now.UTC().Truncate(time.Microsecond)
	for _, at := range anchors {
		if at.IsZero() {
			continue
		}
		floor := at.UTC().Truncate(time.Microsecond)
		if !restart.After(floor) {
			restart = floor.Add(time.Microsecond)
		}
	}
	return restart
}
