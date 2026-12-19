package stallpolicy

import (
	"fmt"
	"strings"
	"time"
)

// HoursText renders a duration as "2h" or "1.5h".
func HoursText(d time.Duration) string {
	return fmt.Sprintf("%gh", d.Hours())
}

// PlanDueText is deadline v (a PlanTask.Due) as a receipt says it, in loc.
func PlanDueText(v string, loc *time.Location) string {
	if at, err := time.Parse(time.RFC3339, v); err == nil {
		return at.In(loc).Format("2006-01-02 15:04 MST")
	}
	return v + " (end of day)"
}

// TimeParser reads a tool due value the way the root's readToolTime does: it
// returns the moment, whether it was a whole day, and an error.
type TimeParser func(v string, now time.Time, loc *time.Location) (time.Time, bool, error)

// NormalizeDue reads task_plan's due v in loc: a day stays a day, anything else
// becomes an RFC 3339 moment. "" stays "". A moment already past is refused.
func NormalizeDue(v string, now time.Time, loc *time.Location, parse TimeParser, dayLayout string) (string, error) {
	if strings.TrimSpace(v) == "" {
		return "", nil
	}
	at, day, err := parse(v, now, loc)
	if err != nil {
		return "", fmt.Errorf("due: %w", err)
	}
	if day {
		return at.Format(dayLayout), nil
	}
	if at.Before(now.Add(-time.Minute)) {
		return "", fmt.Errorf("due %q is already past", strings.TrimSpace(v))
	}
	return at.UTC().Format(time.RFC3339), nil
}

// DueNote is one plan task's deadline facts for the receipt notes.
type DueNote struct {
	expectMinutes int
	source        string
	due           string
	todoID        string
	err           string
}

// NewDueNote builds a receipt note.
func NewDueNote(expectMinutes int, source, due, todoID, err string) DueNote {
	return DueNote{expectMinutes: expectMinutes, source: source, due: due, todoID: todoID, err: err}
}

// PlanDueNotes tells task_plan's caller each task's deadline. defaultEstimate is
// the root default for an unset estimate.
func PlanDueNotes(tasks []DueNote, loc *time.Location, defaultEstimate int) string {
	var b strings.Builder
	for i, t := range tasks {
		if t.err != "" {
			continue
		}
		estimate := t.expectMinutes
		if estimate <= 0 {
			estimate = defaultEstimate
		}
		switch {
		case t.source == SourceAuto:
			fmt.Fprintf(&b, "\nTask %d due: %s (auto: twice the %d-minute estimate, within %s–%s; move it with todo_update's due).",
				i+1, PlanDueText(t.due, loc), estimate, HoursText(AutoDueMin), HoursText(AutoDueMax))
		case t.source == SourceKept:
			fmt.Fprintf(&b, "\nTask %d due: %s (kept from its to-do).", i+1, PlanDueText(t.due, loc))
		case t.source == SourceExplicit && t.todoID != "":
			fmt.Fprintf(&b, "\nTask %d due: %s (as given).", i+1, PlanDueText(t.due, loc))
		case t.source == SourceExplicit:
			fmt.Fprintf(&b, "\nTask %d due: %s (as given, set when it starts).", i+1, PlanDueText(t.due, loc))
		default:
			fmt.Fprintf(&b, "\nTask %d due: set when it starts (its to-do's own if it has one, else %s after the start).",
				i+1, HoursText(AutoDueSpan(t.expectMinutes)))
		}
	}
	return b.String()
}

// HandledAt is the latest time a supervisor acted on a task: the latest review
// at or a follow-up. A zero latest review is ignored.
func HandledAt(latestReviewAt time.Time, followedUpAt *time.Time) time.Time {
	at := latestReviewAt
	if followedUpAt != nil && followedUpAt.After(at) {
		at = *followedUpAt
	}
	return at
}
