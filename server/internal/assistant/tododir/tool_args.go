package tododir

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ReadToolTime parses a model-supplied time in loc: a day ("2006-01-02", day=true), a minute timestamp
// ("2006-01-02T15:04"), or a relative/RFC3339 expression via parseWhen.
func ReadToolTime(
	v string,
	now time.Time,
	loc *time.Location,
	dayLayout string,
	parseWhen func(string, time.Time, *time.Location) (time.Time, error),
) (time.Time, bool, error) {
	v = strings.TrimSpace(v)
	if d, err := time.ParseInLocation(dayLayout, v, loc); err == nil {
		return d, true, nil
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04", v, loc); err == nil {
		return t, false, nil
	}
	t, err := parseWhen(v, now, loc)
	return t, false, err
}

// ParseToolDue parses a due value ("" clears; a day stays a UTC midnight date; a moment stays UTC time).
func ParseToolDue(
	v string,
	now time.Time,
	loc *time.Location,
	dayLayout string,
	parseWhen func(string, time.Time, *time.Location) (time.Time, error),
) (dueAt, dueDate *time.Time, set bool, err error) {
	if strings.TrimSpace(v) == "" {
		return nil, nil, false, nil
	}
	at, day, err := ReadToolTime(v, now, loc, dayLayout, parseWhen)
	if err != nil {
		return nil, nil, true, fmt.Errorf("due: %w", err)
	}
	if day {
		d := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
		return nil, &d, true, nil
	}
	u := at.UTC()
	return &u, nil, true, nil
}

// ParseToolRemind parses a reminder value ("" clears; a day without time or a past moment >1m ago is refused).
func ParseToolRemind(
	v string,
	now time.Time,
	loc *time.Location,
	dayLayout, timeLayout string,
	parseWhen func(string, time.Time, *time.Location) (time.Time, error),
) (remindAt *time.Time, set bool, err error) {
	if strings.TrimSpace(v) == "" {
		return nil, false, nil
	}
	at, day, err := ReadToolTime(v, now, loc, dayLayout, parseWhen)
	if err != nil {
		return nil, true, fmt.Errorf("remind: %w", err)
	}
	if day {
		return nil, true, fmt.Errorf("remind %q is a day: give the time too (2026-11-12 09:00 or RFC 3339)", v)
	}
	if at.Before(now.Add(-time.Minute)) {
		return nil, true, fmt.Errorf("remind %s is in the past (now is %s)", at.In(loc).Format(timeLayout), now.In(loc).Format(timeLayout))
	}
	u := at.UTC()
	return &u, true, nil
}

// ResolveToolConversationID trims raw and resolves "self"/"current" to the caller conversation ID when present.
func ResolveToolConversationID(raw, self string) (string, error) {
	v := strings.TrimSpace(raw)
	if strings.EqualFold(v, "self") || strings.EqualFold(v, "current") {
		if cur := strings.TrimSpace(self); cur != "" {
			return cur, nil
		}
		return "", errors.New(`conversation_id "self" requires a caller conversation`)
	}
	return v, nil
}

// OptionalText reads an optional JSON string argument: set=false when absent, "" when null.
func OptionalText(raw json.RawMessage, name string) (string, bool, error) {
	if raw == nil {
		return "", false, nil
	}
	if string(raw) == "null" {
		return "", true, nil
	}
	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", false, fmt.Errorf("%s must be a string (or null to clear it)", name)
	}
	return v, true, nil
}

// FormatDue renders a to-do's due suffix with relative offset while open.
func FormatDue(
	dueAt *time.Time,
	dueDate string,
	dueBy time.Time,
	hasDueBy, done, overdue bool,
	loc *time.Location,
	dayLayout, timeLayout string,
	ago, until func(time.Time) string,
) string {
	var b strings.Builder
	if dueAt != nil {
		fmt.Fprintf(&b, " · due %s", dueAt.In(loc).Format(timeLayout))
	} else if d, err := time.Parse(dayLayout, dueDate); err == nil {
		fmt.Fprintf(&b, " · due %s (the whole day)", d.Format("2006-01-02 Mon"))
	}
	if hasDueBy && !done {
		if overdue {
			fmt.Fprintf(&b, " (overdue, %s)", ago(dueBy))
		} else {
			fmt.Fprintf(&b, " (%s)", until(dueBy))
		}
	}
	return b.String()
}
