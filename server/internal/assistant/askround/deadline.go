package askround

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/askround/askroundwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	deadlineMin = time.Minute
	deadlineMax = 30 * 24 * time.Hour
)

// DefaultTaken / DefaultNever are the wire values of an expired question ask's `default` (todoAsk.Default): the
// recommended option is taken at the deadline, or nothing is ever taken by default. Owned here with the rule that
// picks them so the assistant root package only wires the record to the ask.
const (
	DefaultTaken = "taken"
	DefaultNever = "never"
)

// ExpiredQuestionDeadline is the deadline question a's to-do shows and what happens at it (#18758): "taken" while
// each recommended option is still taken by default at the deadline (askTodoDue, reversible and not handled yet);
// "never" once nothing will be, for a question that cannot be undone or one whose default failed (askDefaultFailed
// leaves DueAt set and is not retried), both of which keep waiting past the deadline and so keep showing it. None for
// a question asked without one.
func ExpiredQuestionDeadline(a AskTodo) (time.Time, string) {
	switch {
	case a.Deadline.IsZero():
		return time.Time{}, ""
	case !a.Reversible || !a.DueAt.IsZero():
		return a.Deadline, DefaultNever
	case len(a.Recommends) > 0:
		return a.Deadline, DefaultTaken
	default:
		return a.Deadline, ""
	}
}

// Deadline is a question's deadline and each question's recommended option in question order.
type Deadline = askroundwire.Deadline

// DeadlineArgs are ask_user's deadline arguments.
type DeadlineArgs = askroundwire.DeadlineArgs

// ParseDeadline reads a duration from now or an RFC 3339 time. Empty means no deadline.
func ParseDeadline(raw string, now time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	var at time.Time
	if d, err := time.ParseDuration(raw); err == nil {
		at = now.Add(d)
	} else if t, err := time.Parse(time.RFC3339, raw); err == nil {
		at = t
	} else {
		return time.Time{}, fmt.Errorf("deadline %q: give a duration such as 2h or 90m, or an RFC 3339 time", raw)
	}
	if d := at.Sub(now); d < deadlineMin || d > deadlineMax {
		return time.Time{}, fmt.Errorf("deadline %q: must be between 1 minute and 30 days from now", raw)
	}
	return at.UTC(), nil
}

// ReadDeadline checks deadline arguments: a deadline, reversibility, and one recommended existing option per question.
func ReadDeadline(a DeadlineArgs, now time.Time) (Deadline, error) {
	at, err := ParseDeadline(a.Deadline, now)
	if err != nil || at.IsZero() {
		return Deadline{}, err
	}
	if !a.Reversible.Known() {
		return Deadline{}, errors.New("deadline: say whether the decision can be undone (reversible); deleting, sending to other people, spending money and production changes cannot")
	}
	d := Deadline{At: at, Reversible: a.Reversible.Bool()}
	for _, q := range a.Questions {
		rec := strings.TrimSpace(q.Recommend)
		if !slices.ContainsFunc(q.Options, func(o proto.QuestionOption) bool { return strings.TrimSpace(o.Label) == rec }) || rec == "" {
			return Deadline{}, fmt.Errorf("deadline: question %q needs recommend, the label of one of its options", strings.TrimSpace(q.Question))
		}
		d.Recommends = append(d.Recommends, rec)
	}
	return d, nil
}

// Recommend is question i's recommended option when it is one of its options' labels; "" for none.
func Recommend(a DeadlineArgs, i int, options []proto.QuestionOption) string {
	if i >= len(a.Questions) {
		return ""
	}
	rec := strings.TrimSpace(a.Questions[i].Recommend)
	if rec == "" || !slices.ContainsFunc(options, func(o proto.QuestionOption) bool { return strings.TrimSpace(o.Label) == rec }) {
		return ""
	}
	return rec
}

// KeepDecision records the deadline and reversibility on an ask_user card for its history,
// leaving them unset when the caller gave none and never guessing.
func KeepDecision(ix *proto.Interaction, a DeadlineArgs, d Deadline) {
	if !d.At.IsZero() {
		at := d.At.UTC()
		ix.Deadline = &at
	}
	if a.Reversible.Known() {
		r := a.Reversible.Bool()
		ix.Reversible = &r
	}
}

// DeadlineOf reads back the deadline stored on an ask_user interaction.
func DeadlineOf(ix proto.Interaction) (Deadline, bool) {
	var a DeadlineArgs
	if ix.ToolName != "ask_user" || json.Unmarshal(ix.ToolInput, &a) != nil || a.Deadline == "" || !a.Reversible.Known() {
		return Deadline{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, a.Deadline)
	if err != nil {
		return Deadline{}, false
	}
	d := Deadline{At: at.UTC(), Reversible: a.Reversible.Bool()}
	for _, q := range a.Questions {
		d.Recommends = append(d.Recommends, strings.TrimSpace(q.Recommend))
	}
	return d, true
}

// DeadlineText is the card/push line for a deadline; empty without one.
func DeadlineText(l i18n.Lang, loc *time.Location, deadline time.Time, reversible bool, now time.Time) string {
	if deadline.IsZero() {
		return ""
	}
	args := i18n.Args{"when": deadline.In(loc).Format("01-02 15:04")}
	switch {
	case reversible:
		return i18n.T(l, "assistant-reports.deadline_default", args)
	case now.Before(deadline):
		return i18n.T(l, "assistant-reports.deadline_irreversible", args)
	}
	return i18n.T(l, "assistant-reports.deadline_overdue", args)
}

// DefaultReason is the localized reason recorded for a decision taken at its deadline.
func DefaultReason(l i18n.Lang, loc *time.Location, deadline time.Time) string {
	return i18n.T(l, "assistant-reports.deadline_taken_reason", i18n.Args{"when": deadline.In(loc).Format("01-02 15:04")})
}

// MaxTime returns the later instant.
func MaxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// MarkRecommended annotates the recommended option without changing its answer label or the caller's options.
func MarkRecommended(l i18n.Lang, loc *time.Location, qs []proto.Question, d Deadline) {
	if d.At.IsZero() {
		return
	}
	key := "assistant-ask_todo.option_recommended_default"
	if !d.Reversible {
		key = "assistant-ask_todo.option_recommended_irreversible"
	}
	note := i18n.T(l, key, i18n.Args{"when": d.At.In(loc).Format("01-02 15:04")})
	for i := range qs {
		if i >= len(d.Recommends) {
			return
		}
		qs[i].Options = slices.Clone(qs[i].Options)
		for j := range qs[i].Options {
			o := &qs[i].Options[j]
			if strings.TrimSpace(o.Label) != d.Recommends[i] {
				continue
			}
			if desc := strings.TrimSpace(o.Description); desc != "" {
				o.Description = note + "\n" + desc
			} else {
				o.Description = note
			}
			break
		}
	}
}
