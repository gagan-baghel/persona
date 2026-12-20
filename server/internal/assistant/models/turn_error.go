package models

// The turn-error classification lives in the stateless neutral leaf internal/turnerr so the recording module can call
// it without importing the assistant's models. These one-line forwards keep the existing models API and call sites
// (and its tests) unchanged.

import (
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/turnerr"
)

// LauncherTurnFailed identifies a stopped worker whose model request failed.
func LauncherTurnFailed(sess proto.Session) bool { return turnerr.LauncherTurnFailed(sess) }

// LatestTurnError is turnError whatever sess's state now.
func LatestTurnError(sess proto.Session) (text, kind string) {
	return turnerr.LatestTurnError(sess)
}

// TurnErrorCode is what a turn's model API error says is wrong.
func TurnErrorCode(text string) string { return turnerr.TurnErrorCode(text) }

// SessionTurnErrorCode uses the active refusal fallback only for a model-route failure.
func SessionTurnErrorCode(c proto.Session) string { return turnerr.SessionTurnErrorCode(c) }

// AccountPoolRetryAllowed applies the opt-in account-pool retry budget across all conversations.
func AccountPoolRetryAllowed(c proto.Session, retries, limit int) bool {
	return turnerr.AccountPoolRetryAllowed(c, retries, limit)
}

// SignedOut reports whether c's last turn ended "Not logged in".
func SignedOut(c proto.Session) bool { return turnerr.SignedOut(c) }

// UserTurnError reports whether a turn error with code is the user's to fix.
func UserTurnError(code string) bool { return turnerr.UserTurnError(code) }

// RuntimeStepDesync reports a runtime step desync its runtime vouches for.
func RuntimeStepDesync(c proto.Session) bool { return turnerr.RuntimeStepDesync(c) }

// UpstreamInvalidArgument reports the model service's bare generic 400 its runtime vouches for.
func UpstreamInvalidArgument(c proto.Session) bool { return turnerr.UpstreamInvalidArgument(c) }

// TurnErrorTransient reports whether c's turn error is worth a "Continue".
func TurnErrorTransient(c proto.Session) bool { return turnerr.TurnErrorTransient(c) }

// TransientError reports whether a model API error is worth a "Continue".
func TransientError(text string) bool { return turnerr.TransientError(text) }

// TransientRateLimited reports a throttle eligible for backoff.
func TransientRateLimited(c proto.Session) bool { return turnerr.TransientRateLimited(c) }

// PermanentUserError reports whether retrying the same input cannot fix the error.
func PermanentUserError(text string) bool { return turnerr.PermanentUserError(text) }

// RateLimitTurnText recognizes a runtime's rate-limit error.
func RateLimitTurnText(text string) bool { return turnerr.RateLimitTurnText(text) }
