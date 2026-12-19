package parkconsent

import (
	"strings"
	"testing"
	"time"
)

// The card recommends what the supervisor that proposed the delay judged: agreeing, unless its own reason prefers
// doing the work now or the requested time is past a deadline the task was given on purpose (#29059).
func TestRecommendNowFollowsTheProposer(t *testing.T) {
	until := time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)
	lowTraffic := "Run the migration in the low-traffic window at 03:00; it is safer then"
	for _, tc := range []struct {
		name, reason string
		due          time.Time
		want         bool
	}{
		{"postpone, no deadline", lowTraffic, time.Time{}, false},
		{"postpone, deadline after the wake time", lowTraffic, until.Add(24 * time.Hour), false},
		{"postpone, deadline exactly at the wake time", lowTraffic, until, false},
		{"postpone past the deadline", lowTraffic, until.Add(-time.Hour), true},
		{"proposer prefers now", "We could wait for the batch, but it is better to do it now", time.Time{}, true},
		{"proposer says there is no need to wait", "There is no need to wait; parking only to keep the queue short", time.Time{}, true},
		{"negated preference still postpones", "It is not better to do it now; the night window is quieter", time.Time{}, false},
		{"contracted negation still postpones", "It isn't better to do it now", time.Time{}, false},
		{"zh-Hans proposer prefers now", "其实建议现在就做，晚上窗口只是备选", time.Time{}, true}, // i18n-ignore: supervisor prose fixture
		{"zh-Hans negated preference", "不建议现在做，凌晨低峰更安全", time.Time{}, false},     // i18n-ignore: supervisor prose fixture
		{"ja proposer prefers now", "待つ必要はないが、念のため確認したい", time.Time{}, true},     // i18n-ignore: supervisor prose fixture
		{"able to continue is no preference", "Our next step can wait until morning; we can continue then", time.Time{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RecommendNow(tc.reason, until, tc.due); got != tc.want {
				t.Fatalf("RecommendNow(%q, due %v) = %v, want %v", tc.reason, tc.due, got, tc.want)
			}
		})
	}
}

// A statement conditioned on an external event is an external wait even when it names the supervisor's own next step;
// the supervisor's own schedule ("until morning") is not such a condition.
func TestUnconditionalInternalDelay(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"After the upstream release completes we can continue our deployment batch", false},
		{"Resume our work after the release window opens", false},
		{"We can continue once CI passes", false},
		{"我们可以继续，等上游发布窗口打开后再部署", false}, // i18n-ignore: supervisor prose fixture
		{"Resume our work until morning", true},
		{"Our deployment queue is done for tonight; our next step can wait until morning", true},
		{"Waiting for the reviewer", false},
	} {
		if got := UnconditionalInternalDelay(tc.text); got != tc.want {
			t.Errorf("UnconditionalInternalDelay(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}

// Under the autonomous tier a supervisor's own postponement parks without the owner only within the limits: a wake
// time, at most 72 hours ahead, not past a committed deadline, and fewer than two internal postponements in a row.
func TestAutonomousLimits(t *testing.T) {
	now := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
	until := now.Add(8 * time.Hour)
	for _, tc := range []struct {
		name       string
		until, due time.Time
		chain      int
		want       bool
	}{
		{"overnight, no deadline", until, time.Time{}, 0, true},
		{"deadline after the wake time", until, until.Add(time.Hour), 0, true},
		{"deadline exactly at the wake time", until, until, 0, true},
		{"past the deadline", until, until.Add(-time.Hour), 0, false},
		{"no wake time", time.Time{}, time.Time{}, 0, false},
		{"exactly 72 hours ahead", now.Add(AutonomousMaxAhead), time.Time{}, 0, true},
		{"more than 72 hours ahead", now.Add(AutonomousMaxAhead + time.Minute), time.Time{}, 0, false},
		{"second in a row", until, time.Time{}, 1, true},
		{"third in a row", until, time.Time{}, AutonomousMaxChain, false},
	} {
		if got := Autonomous(tc.until, now, tc.due, tc.chain); got != tc.want {
			t.Errorf("%s: Autonomous = %v, want %v", tc.name, got, tc.want)
		}
	}
	if note := AutonomousNote(true); AutonomousNote(false) != "" || !strings.Contains(note, "72 hours") || !strings.Contains(note, "more than 2 in a row") {
		t.Errorf("note does not name the limits: %q", note)
	}
}
