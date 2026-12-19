// Package ownerwait is the side-effect-free core of the unified owner-wait recognition: the state classification,
// the stall-clock interval math, the ask_user grant selection and the card binding/clearing rules. The root assistant
// package owns persistence, signals and the Service wiring and keeps the ledger types; this package only classifies
// the strings and values the root projects to it. It declares no exported record: a new component starts with zero
// app records (archguard app-exported-record), so every entry point is a function over primitives and proto types.
//
// The verdict/state literals mirror the root review state machine (supervise.go); they are strings here so the
// component never imports the root package (an import cycle).
//
//persona:layer library
package ownerwait

import "time"

// Review verdict literals (root review* constants).
const (
	VerdictParked    = "parked"
	VerdictNeedsUser = "needs_user"
	VerdictAccepted  = "accepted"
)

// Supervision state literals (root review* constants).
const (
	StatePendingReview = "pending_review"
	StateUserCheck     = "user_check"
	StateNeedsUser     = "needs_user"
)

// CountsAsWait reports whether a review verdict is an interval waiting on the owner rather than work the Agent owes:
// a parked wait, an explicit needs_user decision, or an accepted review handed to the owner for personal verification
// (user_check). The stall clock must not count these intervals as Agent inactivity; otherwise a task reopened by a
// late report keeps counting the whole owner wait (the observed 369 -> 591 minute growth).
func CountsAsWait(verdict string, userCheck bool) bool {
	if verdict == VerdictParked || verdict == VerdictNeedsUser {
		return true
	}
	return verdict == VerdictAccepted && userCheck
}

// Interval returns the [start, end] inactive interval to remove for one review, or a zero start when the review is
// not an owner wait. nextAt/hasNext describe the following review (the interval ends there); parkEndedAt is the
// parked review's own end stamp; state/updatedAt are the current Supervision state and its last write; now is the
// clock's current time. The root feeds these from its TaskReview ledger.
func Interval(verdict string, userCheck bool, at, parkEndedAt time.Time, nextAt time.Time, hasNext bool,
	state string, updatedAt, now time.Time) (time.Time, time.Time) {
	if !CountsAsWait(verdict, userCheck) {
		return time.Time{}, time.Time{}
	}
	if verdict == VerdictParked {
		end := parkEndedAt
		if end.IsZero() {
			end = updatedAt
			if hasNext {
				end = nextAt
			}
		}
		return at, end
	}
	// A needs_user decision or a user_check verification still current is discounted up to now. A later review ends
	// it there; if the state was reopened without new work, the reopen write (updatedAt) bounds the discount so the
	// post-reopen stretch is still measured.
	if hasNext {
		return at, nextAt
	}
	if (verdict == VerdictNeedsUser && state == StateNeedsUser) ||
		(verdict == VerdictAccepted && userCheck && state == StateUserCheck) {
		return at, now
	}
	return at, updatedAt
}
