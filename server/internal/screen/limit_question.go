package screen

import (
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// LimitQuestionStop is the first choice Claude Code offers when a turn stops on a subscription usage limit:
//
//	What do you want to do?
//	❯ 1. Stop and wait for limit to reset
//	  2. Wait here, then continue automatically at <time>
//	  3. Switch to usage credits
const LimitQuestionStop = "Stop and wait for limit to reset"

// LimitQuestionStopSelected reports whether screen shows Claude Code's usage-limit question with its first choice,
// stop and wait, selected: the last ❯ on the screen (the dialog's cursor, under anything quoted above it) is on that
// choice. False for any other screen: another dialog, the input box, or the question with another choice selected
// (someone is answering it at the computer). A launcher switch is what moves the agent off its limit, so the node
// answers this question with that choice when a switch reaches it (#6237), and the assistant lets a switch go on to
// the node when this question is all the agent waits on (#21797): both read the screen with this.
func LimitQuestionStopSelected(screen string) bool {
	selected := ""
	for line := range strings.SplitSeq(Plain(screen), "\n") {
		if l := strings.TrimSpace(line); strings.HasPrefix(l, "❯") {
			selected = l
		}
	}
	return strings.Contains(selected, LimitQuestionStop)
}

// LimitQuestion reports whether d is Claude Code's usage-limit question (LimitQuestionStop is one of its choices).
func LimitQuestion(d *Dialog) bool {
	if d == nil {
		return false
	}
	for _, o := range d.Options {
		if strings.EqualFold(strings.TrimSpace(o.Label), LimitQuestionStop) {
			return true
		}
	}
	return false
}

// LimitQuestionSpends reports whether o is the usage-limit question's choice that goes on by paying ("Switch to usage
// credits"): the owner's money, never a supervisor's or an automatic pick. The other choices only wait.
func LimitQuestionSpends(d *Dialog, o Option) bool {
	return LimitQuestion(d) && strings.Contains(strings.ToLower(o.Label), "usage credits")
}

// limitAutoContinueRE is the status Claude Code draws under its input box once a turn stopped on a usage limit waits
// to go on by itself: "⚠ Usage limit reached · limit resets 3am / Continuing automatically at 3am · esc to cancel",
// and at the reset "Continuing shortly · esc to cancel". A narrow pane wraps it, so it is matched on the rows joined.
var limitAutoContinueRE = lazyre.New(`(?i)\busage limit reached\b.*\bcontinuing (?:automatically|shortly)\b`)

// LimitAutoContinue reports whether screen ends with Claude Code's usage-limit wait that continues on its own (the
// wait choice of the usage-limit question was taken, or Claude Code took it): below the screen's last rule, the
// status limitAutoContinueRE reads. Nothing on such a screen waits for an answer: the agent goes on at the reset, or
// the person at the computer presses esc. The same words quoted higher up, in the conversation, do not count.
func LimitAutoContinue(screen string) bool {
	lines := strings.Split(Plain(screen), "\n")
	start := 0
	for i := len(lines) - 1; i >= 0; i-- {
		if isRule(lines[i]) {
			start = i + 1
			break
		}
	}
	tail := make([]string, 0, len(lines)-start)
	for _, l := range lines[start:] {
		if t := strings.TrimSpace(l); t != "" {
			tail = append(tail, t)
		}
	}
	return limitAutoContinueRE.MatchString(strings.Join(tail, " "))
}
