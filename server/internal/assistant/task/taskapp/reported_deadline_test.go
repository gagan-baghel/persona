package taskapp

import (
	"testing"
	"time"
)

func TestReportedWaitClockIsConservative(t *testing.T) {
	loc := time.FixedZone("local", 8*3600)
	now := time.Date(2026, 12, 1, 21, 0, 0, 0, loc)
	for _, tc := range []struct {
		text string
		ok   bool
	}{
		{"需主对话在 21:50 后读回完整 1 小时窗口", true}, // i18n-ignore: reproduces Agent input.
		{"Wait until 21:50 for the supervisor to verify", true}, {"Waiting for a reply", false},
		{"Wait until 20:50", false}, {"Wait between 21:10 and 21:50", false}, {"Wait 21:10,21:50", false}, {"Build finished at 21:50", false}, {"Wait 1 hour", false},
		{"Wait until 21:50:30", false}, {"Wait until 2026-12-02 21:50", false},
	} {
		at, ok := ReportedWaitDeadline(tc.text, now, loc)
		if ok != tc.ok || ok && at.In(loc).Format("15:04") != "21:50" {
			t.Errorf("%q: %v %v", tc.text, at, ok)
		}
	}
}
