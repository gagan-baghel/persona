// Package limitwait is how the manager waits out a subscription's usage limit (docs/assistant/agent-work.md "Usage
// limits", #1710): it completes what a session list says of a usage limit (DecorateLimit), says when the limit resets
// and whether its work waits for it or is taken up after it, and when the manager continues that work. It also reads the
// provider-advertised recovery time a failed scheduled run may wait for instead of its fixed retry delay. The assistant's
// root package moved it here whole (#31033) and reads it through aliases under its old names (fleet.go).
//
// It classifies a turn's error through the launchers' error classes (models) and spreads a continuation with
// math/rand, so it is application code.
//
//persona:layer application
package limitwait

import (
	"math/rand/v2"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/safetyrefusal"
	"github.com/nwverse/persona/server/internal/assistant/usagelimit"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Subscription usage limits (docs/assistant/agent-work.md "Usage limits", #1710): a turn a subscription's 5-hour or
// weekly limit refused is no failure to report and nothing for the user to fix. It waits for the reset; the CLI goes
// on by itself when it said so (typing into it would cancel that), otherwise the manager continues it a minute or so
// after the reset (agents_work_act.go). Gateway quota errors with an explicit UTC reset use the same wait.
// Other gateway/API-key errors keep their existing handling.

// sessionTurnErrorCode and userTurnError are models' functions under the names the root's fleet.go gives them.
var (
	sessionTurnErrorCode = models.SessionTurnErrorCode
	userTurnError        = models.UserTurnError
)

const (
	// LimitContinueAfter / LimitContinueSpread: the manager continues a turn its usage limit stopped this long after
	// the reset, spread over LimitContinueSpread so that the agents on one account do not all start in the same second.
	LimitContinueAfter  = models.LimitContinueAfter
	LimitContinueSpread = 30 * time.Second
	// MaxLimitContinues: how many times the manager continues after a usage limit with no turn that did any work in
	// between (a reset read too early: each continuation is refused again at once).
	MaxLimitContinues = 3
	// LimitResumeGrace: how long past its reset a usage-limit wait still counts as one: the CLI resumes, or the manager
	// continues, within it.
	LimitResumeGrace = usagelimit.ResumeGrace
	// maxScheduledRecoveryHorizon bounds provider-advertised recovery timestamps for scheduled-run fallback retries so
	// malformed far-future timestamps fall back to the bounded fixed delay rather than stranding an occurrence.
	maxScheduledRecoveryHorizon = 7 * 24 * time.Hour
)

// usageLimitTurnText recognizes subscription quota without turning a CLI's non-quota 429 into a reset wait.
func usageLimitTurnText(text string) bool {
	if transcript.UsageLimitText(text) {
		return true
	}
	if kind, _ := proto.CLIErrorKind(text); kind != "" {
		return kind == proto.CLIErrorQuota
	}
	return models.ClassifyLauncherError(text) == models.ErrKindUsageLimit
}

// DecorateLimit completes what the session list says of a usage limit (sess decorated with its turn error): Claude
// Code's own line for one counts as one when the node did not say (an older node, an older Claude Code), its reset
// read off its words when they name a time zone. Known gateway quota/capacity wording also completes older nodes
// that did not classify it. A kind the node gave stands. Other kinds carry no usage-limit metadata.
func DecorateLimit(sess *proto.Session) {
	if sess.TurnErrorKind == "" {
		if kind, _ := transcript.GatewayErrorKind(sess.TurnError, sess.UpdatedAt); kind != "" {
			sess.TurnErrorKind = kind
		} else if usageLimitTurnText(sess.TurnError) {
			sess.TurnErrorKind = proto.TurnErrorUsageLimit
		}
	}
	if sess.TurnError == "" || sess.TurnErrorKind != proto.TurnErrorUsageLimit {
		sess.TurnErrorResetsAt, sess.TurnErrorResumes, sess.TurnErrorAfterWork = nil, false, false
		return
	}
	if sess.TurnErrorResetsAt == nil {
		if t, ok := models.UsageLimitResetText(sess.TurnError, sess.UpdatedAt); ok {
			sess.TurnErrorResetsAt = &t
		}
	}
}

// DecorateFetched is DecorateLimit for one session a node returned on request (the assistant's session fetch,
// #34726): a row with no kind or a usage limit is decorated as DecorateLimit does, while a kind the node gave other
// than a usage limit keeps the recovery time and marks the node reported with it, such as a transient error's
// advertised recovery that a failed scheduled run is retried at (#34892). Session lists still go through
// DecorateLimit, whose readers take any reset for a usage limit's.
func DecorateFetched(sess *proto.Session) {
	if sess.TurnErrorKind != "" && sess.TurnErrorKind != proto.TurnErrorUsageLimit {
		return
	}
	DecorateLimit(sess)
}

// UsageLimitReset is when the usage limit that ended sess's turn resets: sess (decorated) stopped on a subscription's
// usage limit whose reset is known.
func UsageLimitReset(sess proto.Session) (time.Time, bool) { return usagelimit.Reset(sess) }

// UsageLimitWaiting: sess stopped on a usage limit and waits it out — its reset is known and not long past: its task
// is not interrupted for the user to continue (a "Continue" before the reset is refused at once).
func UsageLimitWaiting(sess proto.Session, now time.Time) bool { return usagelimit.Waiting(sess, now) }

// LimitTakenUp: sess waits out its usage limit (UsageLimitWaiting) and something goes on with it after the reset:
// its CLI said it would (TurnErrorResumes), or the manager is to continue it or has asked the user (its work's wake or
// card); a CLI that said so goes on even when the reset is not known. Its turn is not told as finished or interrupted
// meanwhile (no push, no task receipt): it goes on. One nothing takes up (the switches off, a CLI that does not
// resume) is told as it ends, as a usage limit the user goes on from.
func LimitTakenUp(sess proto.Session, now time.Time) bool { return usagelimit.TakenUp(sess, now) }

// LimitLookAgain is when a usage-limit wait sess's CLI or the manager takes up is looked at again for its task's
// receipt: once it is over (LimitResumeGrace past the reset), or, with no reset known, a five-hour window later.
func LimitLookAgain(sess proto.Session, now time.Time) time.Time {
	return usagelimit.LookAgain(sess, now)
}

// LimitContinueAt is when the manager continues work a usage limit stopped, the limit resetting at reset: about a
// minute after it (after now, when the reset is already past), spread a little.
func LimitContinueAt(reset, now time.Time) time.Time {
	at := reset
	if at.Before(now) {
		at = now
	}
	return at.Add(LimitContinueAfter + rand.N(LimitContinueSpread)).UTC()
}

// ProviderRecoveryEligible reports whether a terminal scheduled-run failure may defer its automatic retry to a
// provider-advertised recovery time instead of the fixed retry delay. User/client/unrecoverable failures never do.
func ProviderRecoveryEligible(sess proto.Session, text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	switch sess.TurnErrorKind {
	case proto.TurnErrorUser, proto.TurnErrorUnrecoverable, proto.TurnErrorNoOutput, proto.TurnErrorStopped:
		return false
	}
	if proto.UnrecoverableTurnErrorCode(text) != "" {
		return false
	}
	if code := sessionTurnErrorCode(sess); safetyrefusal.BlocksAutoRetry(sess, code) || safetyrefusal.Text(text) ||
		code == proto.TurnErrorImagesTooLarge || code == proto.TurnErrorMediaBudgetExceeded || code == proto.TurnErrorContextTooLong ||
		(userTurnError(code) && !models.TransientError(text)) {
		return false
	}
	return sess.TurnErrorKind != "" || !models.PermanentUserError(text)
}

// ProviderRecoveryAt extracts a trustworthy future recovery time for a terminal scheduled-run provider failure from
// structured session metadata (before DecorateLimit clears non-usage-limit fields) or machine-readable error text.
// Missing, malformed, past, or far-future metadata returns false so the caller retains its fixed-delay fallback.
func ProviderRecoveryAt(raw, decorated proto.Session, text string, anchor, now time.Time) (time.Time, bool) {
	if !ProviderRecoveryEligible(decorated, text) {
		return time.Time{}, false
	}
	var at time.Time
	var has bool
	switch {
	case raw.TurnErrorResetsAt != nil && !raw.TurnErrorResetsAt.IsZero():
		at, has = raw.TurnErrorResetsAt.UTC(), true
	case raw.ModelFallback != nil && raw.ModelFallback.RecoveryExhausted && raw.ModelFallback.RecoveryReset != nil && !raw.ModelFallback.RecoveryReset.IsZero():
		at, has = raw.ModelFallback.RecoveryReset.UTC(), true
	case decorated.ModelFallback != nil && decorated.ModelFallback.RecoveryExhausted && decorated.ModelFallback.RecoveryReset != nil && !decorated.ModelFallback.RecoveryReset.IsZero():
		at, has = decorated.ModelFallback.RecoveryReset.UTC(), true
	default:
		at, has = transcript.ProviderRecoveryAt(text, anchor)
	}
	if !has || !at.After(now) || at.Sub(now) > maxScheduledRecoveryHorizon {
		return time.Time{}, false
	}
	return at.UTC(), true
}
