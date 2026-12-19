package taskapp

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	ParkDefault = 24 * time.Hour
	ParkMin     = time.Minute
	ParkMax     = 14 * 24 * time.Hour
)

// ParseParkUntil reads a park's time: a duration ("3d", "36h", "2d12h", "90m") or an RFC 3339 time; "" is ParkDefault
// from now. It must be ParkMin to ParkMax ahead.
func ParseParkUntil(raw string, now time.Time) (time.Time, error) {
	at, err := ParseReviewParkUntil(raw, now)
	if err == nil && at.After(now.Add(ParkMax)) {
		return time.Time{}, fmt.Errorf("until %q: must be between 1 minute and 14 days from now", strings.TrimSpace(raw))
	}
	return at, err
}

// ParseReviewParkUntil validates syntax and the minimum delay. Only task_review
// can defer the upper bound to the decision-aware park gate.
func ParseReviewParkUntil(raw string, now time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return now.Add(ParkDefault).UTC(), nil
	}
	var at time.Time
	if d, ok := parkDuration(raw); ok {
		at = now.Add(d)
	} else if t, err := time.Parse(time.RFC3339, raw); err == nil {
		at = t
	} else {
		return time.Time{}, fmt.Errorf("until %q: give a duration such as 3d, 36h or 90m, or an RFC 3339 time", raw)
	}
	if at.Sub(now) < ParkMin {
		return time.Time{}, fmt.Errorf("until %q: must be between 1 minute and 14 days from now", raw)
	}
	return at.UTC(), nil
}

// parkDuration reads a duration that may count days ("3d", "2d12h"), which time.ParseDuration does not.
func parkDuration(raw string) (time.Duration, bool) {
	days, rest, hasDays := strings.Cut(raw, "d")
	if !hasDays {
		d, err := time.ParseDuration(raw)
		return d, err == nil
	}
	n, err := strconv.Atoi(days)
	if err != nil || n < 0 || n > 365 {
		return 0, false
	}
	d := time.Duration(n) * 24 * time.Hour
	if rest != "" {
		more, err := time.ParseDuration(rest)
		if err != nil || more < 0 {
			return 0, false
		}
		d += more
	}
	return d, true
}

// ReparkError refuses parking task id again after it was parked parks times in a row with no agent turn in between.
func ReparkError(id string, parks int) error {
	return fmt.Errorf("task %s was parked %d times in a row (re-parked %d times) and its agent did not work in between: a "+
		"task nobody moves is not waiting, it is stuck. It is not parked again. Close it (cancelled, or accepted when what "+
		"was done is enough), or state the real decision for the user: needs_user with why_owner, reason, recommend, options "+
		"and cost_of_waiting", id, parks, parks-1)
}
