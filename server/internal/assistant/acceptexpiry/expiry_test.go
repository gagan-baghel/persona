package acceptexpiry_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/acceptexpiry"
	"github.com/nwverse/persona/server/internal/assistant/settings"
)

func TestRetiredOnlyPastTheWindowAfterTheCloseUnderAutonomous(t *testing.T) {
	closed := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name               string
		policy             string
		asked, closed, now time.Time
		want               bool
	}{
		{"autonomous open task", settings.OrchestrationAutonomous, closed.Add(-time.Hour), time.Time{}, closed.Add(30 * 24 * time.Hour), false},
		{"autonomous claim in flight", settings.OrchestrationAutonomous, time.Time{}, closed, closed.Add(30 * 24 * time.Hour), false},
		{"autonomous just closed", settings.OrchestrationAutonomous, closed.Add(-time.Hour), closed, closed.Add(time.Minute), false},
		{"autonomous at the window", settings.OrchestrationAutonomous, closed.Add(-time.Hour), closed, closed.Add(acceptexpiry.Window), false},
		{"autonomous past the window", settings.OrchestrationAutonomous, closed.Add(-time.Hour), closed, closed.Add(acceptexpiry.Window + time.Second), true},
		{"autonomous asked after the close counts from the ask", settings.OrchestrationAutonomous, closed.Add(3 * 24 * time.Hour), closed, closed.Add(acceptexpiry.Window + time.Hour), false},
		{"autonomous asked after the close, past its own window", settings.OrchestrationAutonomous, closed.Add(3 * 24 * time.Hour), closed, closed.Add(10*24*time.Hour + time.Second), true},
		{"guided past the window never retires", settings.OrchestrationGuided, closed.Add(-time.Hour), closed, closed.Add(30 * 24 * time.Hour), false},
		{"empty policy past the window never retires", "", closed.Add(-time.Hour), closed, closed.Add(30 * 24 * time.Hour), false},
		{"legacy model_led past the window never retires", settings.LegacyOrchestrationModelLed, closed.Add(-time.Hour), closed, closed.Add(30 * 24 * time.Hour), false},
		{"unknown policy past the window never retires", "custom_other", closed.Add(-time.Hour), closed, closed.Add(30 * 24 * time.Hour), false},
	} {
		if got := acceptexpiry.Retired(c.policy, c.asked, c.closed, c.now); got != c.want {
			t.Errorf("%s: Retired = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestCardlessReview(t *testing.T) {
	now := time.Now()
	old := now.Add(-acceptexpiry.Window - time.Hour)
	for _, tc := range []struct {
		noCard, reviewed bool
		msg              string
		asked, closed    time.Time
		want             bool
	}{
		{true, true, "", old, old, true}, {false, true, "", old, old, false}, {true, false, "", old, old, false},
		{true, true, "posted", old, old, false}, {true, true, "", now, old, false}, {true, true, "", old, now, false}, {true, true, "", old, time.Time{}, false},
	} {
		if got := acceptexpiry.CardlessReview(tc.noCard, tc.reviewed, tc.msg, tc.asked, tc.closed, now); got != tc.want {
			t.Error(tc)
		}
	}
}
