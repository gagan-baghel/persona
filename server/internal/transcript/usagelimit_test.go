package transcript

import (
	"testing"
	"time"
)

func TestUsageLimitText(t *testing.T) {
	for text, want := range map[string]bool{
		"You've hit your session limit · resets 4:20pm (Asia/Shanghai)":            true,
		"You've hit your weekly limit · resets Sep 28, 4pm (America/New_York)":     true,
		"  You've hit your Opus limit · resets 9am (UTC)":                          true,
		"You've hit your monthly spend limit.":                                     true,
		"API Error: Request rejected (429) · quota reached":                        false,
		"Fixed it. When you see \"You've hit your session limit\", wait for it.":   false,
		"You've hit your stride, nice work":                                        false,
		"You’ve hit your session limit · resets 4pm (UTC)":                         true,
		"You've hit your target of 90% coverage; next I'll look at the rate limit": false,
		"You've hit your goal. The limit is next":                                  false,
		"": false,
	} {
		if got := UsageLimitText(text); got != want {
			t.Errorf("UsageLimitText(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestUsageLimitReset(t *testing.T) {
	sh, _ := time.LoadLocation("Asia/Shanghai")
	ny, _ := time.LoadLocation("America/New_York")
	at := time.Date(2026, 9, 25, 12, 14, 24, 0, sh) // 04:14:24 UTC
	for _, c := range []struct {
		text string
		at   time.Time
		want time.Time
		ok   bool
	}{
		{"You've hit your session limit · resets 4:20pm (Asia/Shanghai)", at, time.Date(2026, 9, 25, 16, 20, 0, 0, sh), true},
		{"You've hit your session limit · resets 4pm (Asia/Shanghai)", at, time.Date(2026, 9, 25, 16, 0, 0, 0, sh), true},
		{"You've hit your session limit · resets at 4pm (Asia/Shanghai)", at, time.Date(2026, 9, 25, 16, 0, 0, 0, sh), true},
		// Earlier in the day than the error: tomorrow's (a weekly limit's time alone is at most 24 hours off).
		{"You've hit your weekly limit · resets 2:05am (Asia/Shanghai)", at, time.Date(2026, 9, 26, 2, 5, 0, 0, sh), true},
		{"You've hit your Opus limit · resets 12am (Asia/Shanghai)", at, time.Date(2026, 9, 26, 0, 0, 0, 0, sh), true},
		{"You've hit your limit · resets 9am (Asia/Shanghai)", at, time.Date(2026, 9, 26, 9, 0, 0, 0, sh), true},
		{"You've hit your session limit · resets 12:30pm (Asia/Shanghai)", at, time.Date(2026, 9, 25, 12, 30, 0, 0, sh), true},
		// A 5-hour limit resets within five hours (#9386): read three minutes after its reset, the time is the reset
		// just past, not tomorrow's; before the reset it is today's; across midnight tomorrow's.
		{"You've hit your 5-hour limit · resets 1:10pm (Asia/Shanghai)", time.Date(2026, 11, 16, 13, 13, 0, 0, sh),
			time.Date(2026, 11, 16, 13, 10, 0, 0, sh), true},
		{"You've hit your session limit · resets 2:05am (Asia/Shanghai)", at, time.Date(2026, 9, 25, 2, 5, 0, 0, sh), true},
		{"You've hit your 5-hour limit · resets 1:10pm (Asia/Shanghai)", time.Date(2026, 11, 16, 9, 30, 0, 0, sh),
			time.Date(2026, 11, 16, 13, 10, 0, 0, sh), true},
		{"You've hit your 5-hour limit · resets 2am (Asia/Shanghai)", time.Date(2026, 11, 16, 23, 50, 0, 0, sh),
			time.Date(2026, 11, 17, 2, 0, 0, 0, sh), true},
		{"You've hit your 5-hour limit · resets 4:50am (Asia/Shanghai)", time.Date(2026, 11, 16, 23, 50, 0, 0, sh),
			time.Date(2026, 11, 17, 4, 50, 0, 0, sh), true},
		{"Error: You've hit your 5-hour limit · resets 1:10pm (UTC)\nretrying", time.Date(2026, 11, 16, 13, 13, 0, 0, time.UTC),
			time.Date(2026, 11, 16, 13, 10, 0, 0, time.UTC), true},
		// Only the line with the reset names its limit: a weekly limit after a mention of the 5-hour one is tomorrow's.
		{"Earlier: 5-hour limit\nYou've hit your weekly limit · resets 1:10pm (UTC)", time.Date(2026, 11, 16, 13, 13, 0, 0, time.UTC),
			time.Date(2026, 11, 17, 13, 10, 0, 0, time.UTC), true},
		{"You've hit your weekly limit · resets 1:10pm (Asia/Shanghai)", time.Date(2026, 11, 16, 13, 13, 0, 0, sh),
			time.Date(2026, 11, 17, 13, 10, 0, 0, sh), true},
		{"You've hit your weekly limit · resets Sep 28, 4pm (America/New_York)", at, time.Date(2026, 9, 28, 16, 0, 0, 0, ny), true},
		{"You've hit your weekly limit · resets Sep 28 at 4:30pm (America/New_York)", at, time.Date(2026, 9, 28, 16, 30, 0, 0, ny), true},
		{"You've hit your weekly limit · resets Jan 2, 2027, 9am (UTC)", at, time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC), true},
		// A date already past this year is next year's.
		{"You've hit your weekly limit · resets Jan 2, 9am (UTC)", time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC),
			time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC), true},
		// Leap day: rolls into a leap year, stays valid in a leap year, and never fabricates Mar 1 in a non-leap year.
		{"You've hit your weekly limit · resets Feb 29, 4pm (UTC)", time.Date(2027, 12, 30, 10, 0, 0, 0, time.UTC),
			time.Date(2028, 2, 29, 16, 0, 0, 0, time.UTC), true},
		{"You've hit your weekly limit · resets Feb 29, 4pm (UTC)", time.Date(2028, 2, 28, 10, 0, 0, 0, time.UTC),
			time.Date(2028, 2, 29, 16, 0, 0, 0, time.UTC), true},
		{"You've hit your weekly limit · resets Feb 29, 4pm (UTC)", time.Date(2028, 3, 1, 10, 0, 0, 0, time.UTC),
			time.Time{}, false},
		{"You've hit your weekly limit · resets Feb 29, 2027, 4pm (UTC)", at, time.Time{}, false},
		{"You've hit your weekly limit · resets Feb 29, 2028, 4pm (UTC)", at,
			time.Date(2028, 2, 29, 16, 0, 0, 0, time.UTC), true},
		// No time zone: the clock of a machine the reader may not be on.
		{"You've hit your usage limit. Try again at 3:05 PM.", at, time.Time{}, false},
		{"Usage limit reached · limit resets 4:20pm", at, time.Time{}, false},
		{"You've hit your session limit · resets 4:20pm (Not/AZone)", at, time.Time{}, false},
		{"You've hit your session limit · resets 13pm (UTC)", at, time.Time{}, false},
		{"You've hit your weekly limit · resets Feb 30, 4pm (UTC)", at, time.Time{}, false},
		{"You've hit your session limit · resets 4:20pm (Asia/Shanghai)", time.Time{}, time.Time{}, false},
	} {
		got, ok := UsageLimitReset(c.text, c.at)
		if ok != c.ok || !got.Equal(c.want) {
			t.Errorf("UsageLimitReset(%q) = %v %v, want %v %v", c.text, got, ok, c.want, c.ok)
		}
		if ok && got.Location() != time.UTC {
			t.Errorf("UsageLimitReset(%q): %v is not UTC", c.text, got)
		}
	}
}
