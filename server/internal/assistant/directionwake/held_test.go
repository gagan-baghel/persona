package directionwake

import (
	"testing"
	"time"
)

func TestWaitOver(t *testing.T) {
	now := time.Now()
	facts := func(asked, deadline, due time.Time) DecisionFacts {
		return NewDecisionFacts(asked, deadline, due, time.Time{}, time.Time{}, false, true)
	}
	for _, c := range []struct {
		name    string
		d       DecisionFacts
		briefed bool
		over    bool
	}{
		{"just raised", facts(now.Add(-time.Hour), now.Add(23*time.Hour), time.Time{}), true, false},
		{"the briefing is off", facts(now.Add(-time.Hour), time.Time{}, time.Time{}), false, false},
		{"the briefing is off, a day old and near its deadline", facts(now.Add(-WaitFor), now.Add(time.Hour), time.Time{}), false, false},
		{"a day old", facts(now.Add(-WaitFor), time.Time{}, time.Time{}), true, true},
		{"12 hours to its deadline", facts(now.Add(-2*time.Hour), now.Add(12*time.Hour), time.Time{}), true, false},
		{"11 hours to its deadline", facts(now.Add(-2*time.Hour), now.Add(WaitNotice), time.Time{}), true, true},
		{"its deadline already handled", facts(now.Add(-2*time.Hour), now.Add(time.Minute), now), true, false},
	} {
		if got := WaitOver(c.d, c.briefed, now) != ""; got != c.over {
			t.Errorf("%s: over %v, want %v", c.name, got, c.over)
		}
	}
}
