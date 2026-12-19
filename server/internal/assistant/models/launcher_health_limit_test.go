package models

import (
	"testing"
)

// A subscription's usage limit is its own class whatever comes before its words; a gateway's 429, rate limit or quota
// keeps the class it had.
func TestLauncherHealthClassifiesUsageLimits(t *testing.T) {
	for text, want := range map[string]string{
		"You've hit your session limit · resets 4:20pm (Asia/Shanghai)":                              ErrKindUsageLimit,
		"Error: You've hit your weekly limit · resets Sep 28, 4pm (America/New_York)":                ErrKindUsageLimit,
		"You've hit your limit · resets 9am (UTC)":                                                   ErrKindUsageLimit,
		"Claude AI usage limit reached|1790000000":                                                   ErrKindUsageLimit,
		"ERROR: You've hit your usage limit. Upgrade to Pro (<url>) or try again at 3:05 PM.":        ErrKindUsageLimit,
		`stream error: {"codex_error_info":"usage_limit_exceeded"}`:                                  ErrKindUsageLimit,
		`turn/completed: {"codexErrorInfo":"usageLimitExceeded"}`:                                    ErrKindUsageLimit,
		"API Error: Request rejected (429) · quota reached":                                          ErrKindOther,
		`API Error: 429 {"type":"error","error":{"type":"rate_limit_error","message":"rate limit"}}`: ErrKindOther,
		`API Error: 403 {"error":"monthly quota exceeded"}`:                                          ErrKindAuth,
		"You've hit your stride, nice work":                                                          ErrKindOther,
	} {
		if got := ClassifyLauncherError(text); got != want {
			t.Errorf("%q: %s, want %s", text, got, want)
		}
	}
}
