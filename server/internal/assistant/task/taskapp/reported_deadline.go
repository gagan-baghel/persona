package taskapp

import (
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// A bare clock needs explicit wait language. Never guess tomorrow for a past time,
// accept multiple times, or interpret an observation duration as a deadline.
var reportWaitClock = lazyre.New(`\b([01][0-9]|2[0-3]):([0-5][0-9])\b`)
var reportWaitDate = lazyre.New(`\b\d{4}-\d{2}-\d{2}(?:T\d{2}:\d{2}:\d{2}(?:Z|[+-]\d{2}:\d{2}))?\b`)

func ReportedWaitDeadline(text string, now time.Time, loc *time.Location) (time.Time, bool) {
	if loc == nil {
		loc = time.UTC
	}
	dates := reportWaitDate.FindAllString(text, -1)
	if len(dates) == 1 {
		at, err := time.Parse(time.RFC3339, dates[0])
		if len(dates[0]) == len(time.DateOnly) {
			if reportWaitClock.MatchString(text) {
				return time.Time{}, false
			} // Do not discard a separate clock.
			at, err = time.ParseInLocation(time.DateOnly, dates[0], loc)
		}
		return at, err == nil
	}
	if len(dates) != 0 {
		return time.Time{}, false
	}
	lower := strings.ToLower(text)
	// i18n-ignore: literal Agent wait inputs.
	if !containsAny(lower, []string{"wait", "after", "until", "等", "后", "待", "以降", "まで"}) {
		return time.Time{}, false
	}
	clocks := reportWaitClock.FindAllStringSubmatch(text, -1)
	if len(clocks) != 1 || strings.Contains(text, clocks[0][0]+":") {
		return time.Time{}, false
	}
	local := now.In(loc)
	clock, err := time.Parse("15:04", clocks[0][1]+":"+clocks[0][2])
	if err != nil {
		return time.Time{}, false
	}
	at := time.Date(local.Year(), local.Month(), local.Day(), clock.Hour(), clock.Minute(), 0, 0, loc)
	return at, !at.Before(now.Add(ParkMin)) && !at.After(now.Add(ParkMax))
}

func ReportedTimedAction(text string, now time.Time, loc *time.Location) bool {
	at, ok := ReportedWaitDeadline(text, now, loc)
	// i18n-ignore: literal Agent next-action inputs, not an owner approval.
	return ok && at.After(now) && !containsAny(strings.ToLower(text), []string{"approval", "decision", "批准", "拍板", "决定"})
}

func ReportedWaitIntent(text string) bool {
	// i18n-ignore: literal Agent report inputs.
	return containsAny(strings.ToLower(text), []string{"wait", "until", "after", "等", "待", "需主对话", "まで", "以降"})
}

func containsAny(text string, words []string) bool {
	return slices.ContainsFunc(words, func(word string) bool {
		return strings.Contains(text, word) || strings.Contains(word, text)
	})
}
