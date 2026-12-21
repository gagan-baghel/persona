package turnrecovery

import (
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// MaxInvalidArgumentContinues is the hard bound of automatic continues for one failed bare-400 turn under autonomous:
// one on the same model, then one on another healthy model of the same launcher.
const MaxInvalidArgumentContinues = 2

// InvalidArgumentTools returns the tool names the runtime listed as not run after the refusal, or nil when it listed
// none or text does not match the bare generic HTTP 400 shape.
func InvalidArgumentTools(text string) []string {
	text = strings.TrimSpace(text)
	if !InvalidArgumentWords(text) {
		return nil
	}
	if m := notRun.FindStringSubmatch(text); m != nil {
		return strings.Split(m[1], ", ")
	}
	return nil
}

// InvalidArgumentContinue decides the bounded recovery step for a bare generic HTTP 400 given the tier (only autonomous
// recovers by itself; the default tier stops at once on its card), the continues already sent for the failed turn, and
// whether the conversation may run another healthy model of the same launcher for one turn (never when its model is
// fixed: the main conversation, a direction's lead, the background supervisor, a user-picked or pinned model, or when
// no healthy alternative exists). When goOn is false the turn stops and falls back to the Switch model / Retry card.
func InvalidArgumentContinue(autonomous bool, sent int, mayOtherModel bool) (goOn, otherModel bool) {
	switch {
	case !autonomous:
		return false, false
	case sent <= 0:
		return true, false
	case sent == 1 && mayOtherModel:
		return true, true
	}
	return false, false
}

// PickOtherModel returns the ID of the first model in rows other than current that is not unusable (cooling down after
// a capacity shortage or out of quota), trying the launcher's default first, or "" when none is available. User-typed
// custom rows are never chosen.
func PickOtherModel(current string, rows []proto.AgentModel, unusable func(id string) bool) string {
	current = strings.ToLower(strings.TrimSpace(proto.TrimModelWindow(current)))
	same := func(m proto.AgentModel) bool {
		if current == "" {
			return m.Default
		}
		ids := append([]string{m.ID, m.Resolved}, m.Aliases...)
		return slices.ContainsFunc(ids, func(id string) bool {
			return id != "" && strings.EqualFold(proto.TrimModelWindow(strings.TrimSpace(id)), current)
		})
	}
	ordered := slices.Clone(rows)
	slices.SortStableFunc(ordered, func(a, b proto.AgentModel) int {
		switch {
		case a.Default == b.Default:
			return 0
		case a.Default:
			return -1
		}
		return 1
	})
	for _, m := range ordered {
		if m.ID == "" || m.Custom || same(m) || unusable != nil && unusable(m.ID) {
			continue
		}
		return m.ID
	}
	return ""
}

// CarriesTransientCount reports whether a transient turn carries its retry count from the previous turn's wait text.
// A runtime step desync or bare 400 carries the count only from a turn of its own kind, so earlier transient errors of
// another kind do not consume its bounded continues.
func CarriesTransientCount(invalidArg, desync bool, lastWait string) bool {
	if invalidArg {
		return InvalidArgumentWaitWords(lastWait)
	}
	return !desync || DesyncWords(lastWait)
}

// CarryCounts copies retry and wake counters from the previous blocked turn when the same wait continues.
func CarryCounts(cur, prev proto.WorkState, turnErrorAfterWork, invalidArg, desync, rateLimited bool, launcher, prevLauncher string, prevRetries, prevWakes, prevRateLimitRetries int) (retries, wakes, rateLimitRetries int, rateLimitLauncher string) {
	switch limit := !cur.ResetsAt.IsZero(); {
	case prev.Phase != proto.WorkBlocked || cur.Phase != proto.WorkBlocked:
	case limit != (!prev.ResetsAt.IsZero()):
	case limit:
		if !turnErrorAfterWork && !cur.ResetsAt.After(prev.ResetsAt) {
			retries = prevRetries
		}
	case prev.On == cur.On:
		retries, wakes = prevRetries, prevWakes
		if !CarriesTransientCount(invalidArg, desync, prev.Wait) {
			retries = 0
		}
		if cur.On == proto.WaitTransient && rateLimited && prevLauncher == launcher {
			rateLimitRetries, rateLimitLauncher = prevRateLimitRetries, prevLauncher
		}
	}
	return retries, wakes, rateLimitRetries, rateLimitLauncher
}

// InvalidArgumentStoppedWork builds the blocked-on-user work state (with its Switch model / Retry prompt question)
// used when a bare 400 stops in the default tier or after autonomous recovery exhausts its bound.
func InvalidArgumentStoppedWork(l i18n.Lang, errText, handledLabel, skipLabel string, turnAt, at time.Time) proto.WorkState {
	return proto.WorkState{
		Phase: proto.WorkBlocked, On: proto.WaitUser, TurnAt: turnAt, At: at, By: "rule",
		Line: textfmt.Clip(textfmt.OneLine(i18n.T(l, "assistant-agents_work.upstream_invalid_argument_stopped", i18n.Args{"error": errText})), 60),
		Questions: []proto.Question{{
			Question: i18n.T(l, "assistant-agents_work.upstream_invalid_argument_ask", i18n.Args{"error": textfmt.Clip(textfmt.OneLine(errText), 300)}),
			Header:   i18n.T(l, "assistant-agents_work.header_model"),
			Options:  []proto.QuestionOption{{Label: handledLabel}, {Label: skipLabel}},
		}},
	}
}

// StoppedLine formats a clipped one-line stopped status under assistant-agents_work.<key>.
func StoppedLine(l i18n.Lang, key, errText string) string {
	return textfmt.Clip(textfmt.OneLine(strings.TrimSpace(i18n.T(l, "assistant-agents_work."+key, i18n.Args{"error": errText}))), 120)
}

// StoppedTransientLine returns the stopped work-state summary line for a transient error whose retry budget ended.
func StoppedTransientLine(l i18n.Lang, assistant, rateLimited, capacityUnavailable, upstreamUnavailable bool, errText string, repeatedNoProgress bool) string {
	switch {
	case repeatedNoProgress:
		return textfmt.Clip(textfmt.OneLine(i18n.T(l, "assistant-agents_work.upstream_repeated_no_progress_stopped", i18n.Args{"error": errText})), 300)
	case rateLimited && !assistant:
		return i18n.T(l, "assistant-agents_work.rate_limit_switch_launcher")
	case rateLimited:
		return i18n.T(l, "assistant-agents_work.rate_limit_stopped")
	case capacityUnavailable && !assistant:
		return i18n.T(l, "assistant-agents_work.capacity_queued_switch_launcher")
	case capacityUnavailable:
		return i18n.T(l, "assistant-agents_work.capacity_queued_stopped")
	case upstreamUnavailable:
		return textfmt.Clip(textfmt.OneLine(i18n.T(l, "assistant-agents_work.upstream_unavailable_stopped", i18n.Args{"error": errText})), 300)
	default:
		return textfmt.Clip(textfmt.OneLine(i18n.T(l, "assistant-agents_work.model_error", i18n.Args{"error": errText})), 60)
	}
}

// CleanWorkerProcessExit reports whether a session's turn ended because its local Antigravity worker process exited
// cleanly (0) or was terminated by SIGTERM/SIGKILL (#21106). That is a local process stop, not a model-service error.
func CleanWorkerProcessExit(c proto.Session) bool {
	if c.TurnErrorKind != "" && c.TurnErrorKind != proto.TurnErrorStopped {
		return false
	}
	switch strings.TrimSpace(c.TurnError) {
	case "agy acp exited (0)", "agy acp exited (SIGTERM)", "agy acp exited (SIGKILL)":
		return true
	default:
		return false
	}
}

// LimitLine formats a usage-limit wait line in l: when the CLI resumes by itself, or when the limit resets.
func LimitLine(l i18n.Lang, reset time.Time, resumes bool, now time.Time, loc *time.Location) string {
	if resumes {
		return i18n.T(l, "assistant-agents_work.limit_resumes", i18n.Args{"time": LimitClock(reset, now, loc)})
	}
	return i18n.T(l, "assistant-agents_work.limit_resets", i18n.Args{"time": LimitClock(reset, now, loc)})
}

// LimitClock formats when a usage limit resets in loc: the time of day when that is today, with month and day when it
// is another day (tomorrow morning, a weekly limit).
func LimitClock(reset, now time.Time, loc *time.Location) string {
	r, n := reset.In(loc), now.In(loc)
	if r.YearDay() == n.YearDay() && r.Year() == n.Year() {
		return r.Format("15:04")
	}
	return r.Format("01-02 15:04")
}

// WakeAfter computes the delay until the next wake: checkMinutes (2–240, else 10) doubled per wake, capped at an hour
// (or checkMinutes when longer).
func WakeAfter(checkMinutes, wakes int) time.Duration {
	m := checkMinutes
	if m < 2 || m > 240 {
		m = 10
	}
	base := time.Duration(m) * time.Minute
	if wakes <= 0 {
		return base
	}
	capDur := max(time.Hour, base)
	d := base
	for i := 0; i < wakes && d < capDur; i++ {
		if d > capDur/2 {
			return capDur
		}
		d *= 2
	}
	return min(d, capDur)
}
