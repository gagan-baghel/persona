// Package watchstall implements the watch stall guards: an independent maximum wait and an
// unchanged-reading limit for a command watch or parked external wait, plus the supervisor-to-main
// escalation window. It is a zero-state library the root Service reaches through exported values
// and functions; it performs no I/O and owns no persistence or delivery.
//
//persona:layer library
package watchstall

import (
	"strconv"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// Defaults are deliberately conservative: the incident behind this feature waited hours with an
// unchanged reading and a long until. Four hours max wait and 90 minutes unchanged wake the
// supervisor within a workday while leaving normal 1-3h replays alone.
const (
	DefaultMaxWait    = 4 * time.Hour
	DefaultStallAfter = 90 * time.Minute
	DefaultEscalate   = 30 * time.Minute

	MaxWaitMinMinutes    = 1
	MaxWaitMaxMinutes    = 1440
	StallAfterMinMinutes = 1
	StallAfterMaxMinutes = 1440
	EscalateMinMinutes   = 1
	EscalateMaxMinutes   = 120
)

// Settings is the persisted watch-stall configuration shape, owned by the contract package so the
// root profile and this component share one counted record. The alias keeps call sites concise;
// aliases add no domain record count.
type Settings = assistantwire.WatchStallSettings

// Config is the settings view the pure evaluation takes; it is the same persisted shape.
type Config = Settings

// View is the effective, non-pointer projection sent to clients that render the settings card.
type View = assistantwire.WatchStallView

// Projection resolves the persisted settings to effective values for the profile view.
func Projection(s Settings) View {
	return View{
		WatchStallGuard:          GuardOn(s),
		WatchMaxWaitMinutes:      MaxWaitMinutes(s),
		WatchStallAfterMinutes:   StallAfterMinutes(s),
		WatchStallEscalateMinute: int(EscalateDuration(s) / time.Minute),
	}
}

// GuardOn is the master switch; nil defaults to on so existing installs get the backstop.
func GuardOn(c Settings) bool { return c.WatchStallGuard == nil || *c.WatchStallGuard }

func minutesOrDefault(p *int, def time.Duration) int {
	if p == nil {
		return int(def / time.Minute)
	}
	return *p
}

// MaxWaitMinutes returns the effective default outer bound in minutes. Invalid values fall back
// to the built-in default; zero is valid and means the default detector is off.
func MaxWaitMinutes(c Settings) int {
	n := minutesOrDefault(c.WatchMaxWaitMinutes, DefaultMaxWait)
	if n < 0 || n > MaxWaitMaxMinutes {
		return int(DefaultMaxWait / time.Minute)
	}
	return n
}

// StallAfterMinutes returns the effective unchanged-reading bound in minutes. Invalid values fall
// back to the default; zero disables the detector by default.
func StallAfterMinutes(c Settings) int {
	n := minutesOrDefault(c.WatchStallAfterMinutes, DefaultStallAfter)
	if n < 0 || n > StallAfterMaxMinutes {
		return int(DefaultStallAfter / time.Minute)
	}
	return n
}

// EscalateDuration is the supervisor-no-action window before the main conversation is told once.
func EscalateDuration(c Settings) time.Duration {
	n := minutesOrDefault(c.WatchStallEscalateMinutes, DefaultEscalate)
	if n < EscalateMinMinutes || n > EscalateMaxMinutes {
		return DefaultEscalate
	}
	return time.Duration(n) * time.Minute
}

// Bounds resolves the effective max-wait and unchanged-reading bounds for one watch condition. A
// positive per-watch value wins; zero falls back to the setting default (a setting of zero means
// that detector is off by default); -1 switches the detector off for this watch. Returned
// durations are zero when the detector is disabled.
func Bounds(c Settings, w db.ParkWatchCondition) (maxWait, stallAfter time.Duration) {
	switch {
	case w.MaxWaitS < 0:
	case w.MaxWaitS > 0:
		maxWait = time.Duration(w.MaxWaitS) * time.Second
	default:
		if m := MaxWaitMinutes(c); m > 0 {
			maxWait = time.Duration(m) * time.Minute
		}
	}
	switch {
	case w.StallAfterS < 0:
	case w.StallAfterS > 0:
		stallAfter = time.Duration(w.StallAfterS) * time.Second
	default:
		if m := StallAfterMinutes(c); m > 0 {
			stallAfter = time.Duration(m) * time.Minute
		}
	}
	return maxWait, stallAfter
}

// ValidateWrite checks the three integer settings accepted by the settings endpoint/tool. It
// returns the first violation's English message; the root maps it to an HTTP error or i18n key.
func ValidateWrite(maxWait, stallAfter, escalate *int) string {
	if m := maxWait; m != nil && (*m < 0 || *m > MaxWaitMaxMinutes) {
		return "watch_max_wait_minutes must be an integer from 0 to 1440"
	}
	if m := stallAfter; m != nil && (*m < 0 || *m > StallAfterMaxMinutes) {
		return "watch_stall_after_minutes must be an integer from 0 to 1440"
	}
	if m := escalate; m != nil && (*m < EscalateMinMinutes || *m > EscalateMaxMinutes) {
		return "watch_stall_escalate_minutes must be an integer from 1 to 120"
	}
	return ""
}

// IntKeys returns the persona_settings i18n keys for one integer setting's short name (the
// assistant.* catalog key is "assistant."+name). It keeps the repeated suffix convention in the
// component so root registration names each setting once.
func IntKeys(name string) (bad, unchanged, change, saved string) {
	const p = "assistant-settings_tool."
	return p + "bad_" + name, p + name + "_unchanged", p + "change_" + name, p + name + "_saved"
}

// CatalogKey returns the manager catalog key for a short setting name.
func CatalogKey(name string) string { return "assistant." + name }

// Guard i18n/card keys and the applied notice, kept here so the root registration names only its
// profile field and the shared bool-setting primitive.
const (
	GuardName      = "watch_stall_guard"
	GuardUnchanged = "assistant.watch_stall_guard is unchanged"
	GuardChangeKey = "assistant-settings_tool.change_watch_stall_guard"
	GuardApplied   = "assistant.watch_stall_guard is %v from the next supervision pass; hit and repeated-failure watch wakes are unchanged."
)

// EscalateMinutes is the effective escalation window in whole minutes.
func EscalateMinutes(c Settings) int { return int(EscalateDuration(c) / time.Minute) }

// EscalateAfter resolves the per-incident window: a positive persisted override wins, otherwise the
// caller's generic default (the existing stuck escalation cadence) applies.
func EscalateAfter(overrideSeconds int, fallback time.Duration) time.Duration {
	if overrideSeconds > 0 {
		return time.Duration(overrideSeconds) * time.Second
	}
	return fallback
}

// IntNames are the three bounded integer setting short names in registration order.
var IntNames = []string{"watch_max_wait_minutes", "watch_stall_after_minutes", "watch_stall_escalate_minutes"}

// IntRange reports the accepted inclusive bounds for an integer setting by short name.
func IntRange(name string) (lo, hi int) {
	switch name {
	case "watch_max_wait_minutes":
		return 0, MaxWaitMaxMinutes
	case "watch_stall_after_minutes":
		return 0, StallAfterMaxMinutes
	default:
		return EscalateMinMinutes, EscalateMaxMinutes
	}
}

// IntValue reads the effective value of an integer setting by short name.
func IntValue(c Settings, name string) int {
	switch name {
	case "watch_max_wait_minutes":
		return MaxWaitMinutes(c)
	case "watch_stall_after_minutes":
		return StallAfterMinutes(c)
	default:
		return EscalateMinutes(c)
	}
}

// ApplyPatch copies the non-nil fields of patch into dst. The HTTP write path persists through the
// root Settings; this keeps the field mapping in the component.
func ApplyPatch(dst, patch *Settings) {
	if patch == nil {
		return
	}
	if patch.WatchStallGuard != nil {
		dst.WatchStallGuard = patch.WatchStallGuard
	}
	if patch.WatchMaxWaitMinutes != nil {
		dst.WatchMaxWaitMinutes = patch.WatchMaxWaitMinutes
	}
	if patch.WatchStallAfterMinutes != nil {
		dst.WatchStallAfterMinutes = patch.WatchStallAfterMinutes
	}
	if patch.WatchStallEscalateMinutes != nil {
		dst.WatchStallEscalateMinutes = patch.WatchStallEscalateMinutes
	}
}

// MaxWaitBeforeUntil reports whether a positive per-watch max wait is strictly shorter than the
// time left until the park until deadline; the until deadline owns the final wake. A non-positive
// max wait (setting default or off) always passes here.
func MaxWaitBeforeUntil(maxWaitS int, untilRemaining time.Duration) bool {
	if maxWaitS <= 0 {
		return true
	}
	return time.Duration(maxWaitS)*time.Second < untilRemaining
}

// MaxWaitOverUntilMessage is the root error text for a max wait that is not shorter than until.
// untilRFC3339 is the formatted deadline the caller already computed.
func MaxWaitOverUntilMessage(maxWaitS int, untilRFC3339 string) string {
	return "watch max_wait_s (" + strconv.Itoa(maxWaitS) + " seconds) must be shorter than the park until (" +
		untilRFC3339 + "); the until deadline owns the final wake"
}
