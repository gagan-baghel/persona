// Package parkconsent reads a supervisor's own words about postponing its task, for the internal-delay consent
// (assistant/park_delay_consent.go, #24561, #29059): whether the next step is unconditionally the supervisor's own,
// whether the supervisor itself would rather do the work now, and so which answer the owner's card recommends. It
// holds no state and runs nothing; the assistant's root package holds the consent and calls it
// (docs/server/architecture.md "The assistant root package").
//
//persona:layer library
package parkconsent

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// RecommendNow reports whether the consent card recommends doing the work now rather than agreeing to postpone it
// until until: only when the supervisor's reason itself prefers now (PrefersNow) or until is past due (PastDue). The
// supervisor asked to postpone, so otherwise agreeing is what it judged and what the card recommends.
func RecommendNow(reason string, until, due time.Time) bool {
	return PastDue(until, due) || PrefersNow(reason)
}

// Under orchestration_policy=autonomous the owner has handed the scheduling of supervised work to their supervisors,
// so a trusted supervisor's own reversible postponement with a known wake time is parked without a consent card
// (assistant/park_delay_consent.go). Autonomous holds the limits past which it still asks the owner.
const (
	// AutonomousMaxAhead is the furthest wake time a postponement takes without the owner: a longer pause is a
	// priority call, not a scheduling detail.
	AutonomousMaxAhead = 72 * time.Hour
	// AutonomousMaxChain is how many internal postponements in a row, with no agent turn in between, a task takes
	// without the owner: repeated self-postponement is "stuck, not waiting", which the re-park limits exist for.
	AutonomousMaxChain = 2
	// ConsentWake is the wake condition the hub fills in for an internal delay that gave none, for the consent card.
	ConsentWake = "The owner decides whether to postpone; after consent, the recorded time arrives"
	// AutonomousWake replaces ConsentWake on a postponement parked without a card, since no owner is asked.
	AutonomousWake = "The recorded time arrives and the supervisor resumes its own next step"
)

// Autonomous reports whether a supervisor's internal postponement to until, asked for at now, may park without the
// owner under the autonomous tier: until is set and at most AutonomousMaxAhead away, not past due (a deadline the task
// was given on purpose; zero: none), and the task has fewer than AutonomousMaxChain internal postponements in a row
// (chain). The tier and who is asking are the caller's to check.
func Autonomous(until, now, due time.Time, chain int) bool {
	return !until.IsZero() && until.Sub(now) <= AutonomousMaxAhead && !PastDue(until, due) && chain < AutonomousMaxChain
}

// AutonomousNote is what the supervisor's tool answer adds when its postponement parked without the owner (parked).
func AutonomousNote(parked bool) string {
	if !parked {
		return ""
	}
	return fmt.Sprintf(" This was your own postponement under the autonomous tier, so it was parked without asking "+
		"the owner; the task shows the reason and the wake time. A postponement past the task's due time, more than %d "+
		"hours ahead, or more than %d in a row still asks the owner.", int(AutonomousMaxAhead.Hours()), AutonomousMaxChain)
}

// PastDue reports whether until is after due, a deadline the task was given on purpose; the zero due is none.
func PastDue(until, due time.Time) bool {
	return !due.IsZero() && until.After(due)
}

// PrefersNow reports whether the supervisor's own reason for the delay says the work had better not wait
// ("we could also do it now", "no need to wait"). Being able to continue is not such a preference: an internal delay
// always could continue, and asking to postpone is the supervisor's judgment that it should not yet. A negated
// preference ("not better to do it now", "不建议现在") does not count.
func PrefersNow(reason string) bool {
	text := strings.ToLower(reason)
	// Each says the work should happen now; "not " or a negation right before one ("not better to do it now",
	// "不建议现在") turns it around.
	now := []string{ // i18n-ignore: matching supervisor prose in en/zh-Hans/ja, not user-facing copy
		"better to do it now", "better do it now", "rather do it now", "should do it now", "prefer to do it now",
		"prefer doing it now", "prefer to continue now", "prefer to proceed now", "recommend doing it now",
		"recommend continuing now", "最好现在", "建议现在", "建议立即", "应该现在", "更适合现在", // i18n-ignore: supervisor prose matched as data
		"今すぐ進めるべき", "今すぐ進めたほうが", // i18n-ignore: supervisor prose matched as data
	}
	negated := []string{"not", "n't", "不", "没", "别"} // i18n-ignore: supervisor prose matched as data
	for _, phrase := range now {
		i := strings.Index(text, phrase)
		if i < 0 {
			continue
		}
		before := strings.TrimRight(text[:i], " ")
		if slices.ContainsFunc(negated, func(n string) bool { return strings.HasSuffix(before, n) }) {
			continue
		}
		return true
	}
	// Each says waiting is unnecessary, so it is already the preference for now.
	noWait := []string{"no need to wait", "need not wait", "needn't wait", "无需等待", "不必等待", "不用等待", // i18n-ignore: supervisor prose matched as data
		"待つ必要はない", "待たなくてよい"} // i18n-ignore: supervisor prose matched as data
	return slices.ContainsFunc(noWait, func(p string) bool { return strings.Contains(text, p) })
}

// UnconditionalInternalDelay reports whether text says the next step is unconditionally the supervisor's own. It
// rejects a statement conditioned on an external event ("after CI passes we can continue"), which describes an
// external wait even when it names our own Agent.
func UnconditionalInternalDelay(text string) bool {
	text = strings.ToLower(text)
	phrases := []string{ // i18n-ignore: matching supervisor prose in en/zh-Hans/ja, not user-facing copy
		"our next step", "our own next step", "we can continue", "we can proceed", "we can do it",
		"we could continue", "we could proceed", "we could do it", "we will continue", "we will proceed",
		"the agent can continue", "the agent can proceed", "the agent can do", "the worker can continue",
		"the worker can proceed", "the supervisor can continue", "the supervisor can proceed",
		"the next step is ours", "continue ourselves", "proceed ourselves", "do it ourselves",
		"resume our work", "resume the work", "our own schedule",
		"no external event is needed", "nothing external is needed",
		"内部下一步", "下一步由我们", "我们可以现在继续", "我们可以现在推进", "我们现在就能做", "我们可以继续", // i18n-ignore: supervisor prose matched as data, not UI copy
		"主管可以继续", "agent 可以继续", "agent 可以推进", "worker 可以继续", "无需外部事件", "不需要外部变化", // i18n-ignore: supervisor prose matched as data, not UI copy
		"我们自己的节奏", // i18n-ignore: supervisor prose matched as data, not UI copy
	}
	conditionals := []string{"when ", "after ", "once ", "until ", "if ", "unless ", "depending on", "following ", // i18n-ignore: matches supervisor prose, not UI text
		"之后", "然后", "如果", "除非", "等上游", "等外部", "待外部", "等 CI", "等 ci"} // i18n-ignore: supervisor prose matched as data, not UI copy
	// A condition after the phrase only counts when it names an external event. "until morning" and "after lunch"
	// are the supervisor's own schedule, not an upstream dependency.
	postMarkers := []string{"when ", "after ", "once ", "if ", "unless ", "depending on", "following ", // i18n-ignore: supervisor prose matched as data
		"如果", "除非", "等上游", "等外部", "待外部", "等 ci"} // i18n-ignore: supervisor prose matched as data
	externalCues := []string{"upstream", "release", "ci", "pr", "pull request", "review", "merge", "deploy", // i18n-ignore: external-event vocabulary in supervisor prose
		"approval", "reply", "response", "external", "someone else", "maintainer",
		"上游", "外部", "发布", "合并", "评审", "回复", "部署"} // i18n-ignore: supervisor prose matched as data
	for _, sentence := range strings.FieldsFunc(text, func(r rune) bool {
		return r == '\n' || r == '.' || r == ';' || r == '。' || r == '；'
	}) {
		for _, phrase := range phrases {
			i := strings.Index(sentence, phrase)
			if i < 0 {
				continue
			}
			before := sentence[:i]
			after := sentence[i+len(phrase):]
			if slices.ContainsFunc(conditionals, func(marker string) bool { return strings.Contains(before, marker) }) {
				continue
			}
			if slices.ContainsFunc(postMarkers, func(marker string) bool { return strings.Contains(after, marker) }) &&
				slices.ContainsFunc(externalCues, func(cue string) bool { return strings.Contains(after, cue) }) {
				continue
			}
			return true
		}
	}
	return false
}
