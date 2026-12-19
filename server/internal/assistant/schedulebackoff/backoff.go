// Package schedulebackoff owns the durable exponential backoff state machine for scheduled tasks whose runs fail
// with deterministic configuration or credential codes (a stale pinned model alias, refused auth, a signed-out
// profile, or an unusable refusal fallback). The assistant root package resolves turn-error codes with its existing
// classifiers and wires this pure state machine to the Task counters, which stay fields of the root Task and are
// persisted in the assistant.tasks settings document.
//
//persona:layer library
package schedulebackoff

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// StatusFailed is ScheduleRun.Status's failed value (the root package's runFailed constant).
	StatusFailed = "failed"
	// StatusOK is ScheduleRun.Status's ok value (the root package's runOK constant).
	StatusOK = "ok"
	// BaseDelay is the backoff after the first consecutive deterministic failure.
	BaseDelay = 5 * time.Minute
	// MaxDelay caps the exponential growth: 5m, 10m, 20m, 40m, 1h, 1h, ...
	MaxDelay = time.Hour
)

// IsCode reports whether code is a deterministic, owner-fixable configuration/credential failure: re-dispatching
// the unchanged task cannot succeed.
func IsCode(code string) bool {
	switch code {
	case proto.TurnErrorModelRoute,
		proto.TurnErrorAuthFailed,
		proto.TurnErrorNotLoggedIn,
		proto.TurnErrorModelFallbackUnavailable:
		return true
	}
	return false
}

// Code returns the deterministic code for a failed run, or "" when the failure is transient or unknown. The
// session-resolved code is the node's structured TurnErrorCode after the root's precedence rules (for example a
// 503 preserved as upstream_unavailable even when its words also match model_route, #13372): when it is non-empty
// it is authoritative, so a transient session code must not be overridden by a text classification of the same
// error. The text code is consulted only when the session resolved no code at all.
func Code(sessionCode, textCode string) string {
	if sessionCode != "" {
		if IsCode(sessionCode) {
			return sessionCode
		}
		return ""
	}
	if IsCode(textCode) {
		return textCode
	}
	return ""
}

// Delay is the exponential backoff for the n-th consecutive deterministic failure: n=1 -> 5m, n=2 -> 10m,
// n=3 -> 20m, n=4 -> 40m, n>=5 -> MaxDelay.
func Delay(consecutive int) time.Duration {
	if consecutive < 1 {
		consecutive = 1
	}
	d := BaseDelay
	for n := 1; n < consecutive; n++ {
		if d >= MaxDelay/2 {
			return MaxDelay
		}
		d *= 2
	}
	return min(d, MaxDelay)
}

// Active reports whether the backoff deadline is still in the future at now.
func Active(until, now time.Time) bool { return !until.IsZero() && until.After(now) }

// Advance applies a terminal run outcome to a task's persisted counters (pointers to the root Task fields). It
// returns the deterministic code that armed or extended the backoff, or "" for non-failed or non-deterministic
// outcomes. The caller holds the schedule lock.
func Advance(fails *int, until *time.Time, status, code string, now time.Time) string {
	if status != StatusFailed || !IsCode(code) {
		return ""
	}
	*fails++
	*until = now.UTC().Add(Delay(*fails))
	return code
}

// Apply updates a task's counters for a terminal run outcome: a successful run resets the state; a failed run with
// a deterministic code arms or extends the backoff. Other outcomes (skipped, transient) leave the state unchanged.
// The caller holds the schedule lock.
func Apply(fails *int, until *time.Time, status, code string, now time.Time) string {
	if status == StatusOK {
		Reset(fails, until)
		return ""
	}
	return Advance(fails, until, status, code, now)
}

// Reset clears the consecutive-failure state (successful run, owner re-arm, re-enable, manual Run-now).
func Reset(fails *int, until *time.Time) {
	*fails = 0
	*until = time.Time{}
}

// ClampNext is the max-clamp for a next-due moment: an active backoff moves an earlier cadence next up to the
// deadline only when the task is enabled and its cadence next is non-zero and earlier than the deadline. A later
// cadence next (for example a daily task whose next run is tomorrow after a five-minute backoff) is kept, so the
// scheduler neither wakes early nor reports a false next run.
func ClampNext(enabled bool, next, until, now time.Time) time.Time {
	if enabled && !next.IsZero() && Active(until, now) && next.Before(until) {
		return until
	}
	return next
}
