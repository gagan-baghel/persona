package taskapp

import (
	"testing"
	"time"
)

func TestParkRestoreTimeline(t *testing.T) {
	local := time.FixedZone("CST", 8*60*60)
	at := time.Date(2026, 12, 9, 20, 16, 0, 0, local)
	work, check := at.Add(54*time.Minute), at.Add(56*time.Minute)
	until := time.Date(2026, 12, 9, 22, 40, 0, 0, local)
	for _, tc := range []struct {
		name       string
		state      string
		endedAt    time.Time
		until      time.Time
		blocked    bool
		wantParked bool
	}{
		{"valid", "", work, until, false, true},
		{"expired during the turn", "", work, work.Add(time.Minute), false, false},
		{"never parked", "", time.Time{}, time.Time{}, false, false},
		{"previously ended", "", work.Add(-time.Minute), until, false, false},
		{"wait event landed", "", work, until, true, false},
		{"newer review", "pending_review", work, until, false, false},
		{"rework", "rework", work, until, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var restoredAt time.Time
			state, endedAt := tc.state, tc.endedAt
			changed, absorb := RestoreParkAfterSideTurn(&state, tc.until, work, check, &endedAt, &restoredAt, tc.blocked)
			if changed != tc.wantParked || absorb != tc.wantParked {
				t.Fatalf("restoration changed=%v absorbed=%v, want %v", changed, absorb, tc.wantParked)
			}
			if !tc.wantParked {
				if state != tc.state || !endedAt.Equal(tc.endedAt) || !restoredAt.IsZero() {
					t.Fatal("a rejected restore changed the review")
				}
				return
			}
			if state != parkedState || !endedAt.IsZero() || !restoredAt.Equal(check) {
				t.Fatalf("restored state=%q ended=%v restored=%v", state, endedAt, restoredAt)
			}
			if changed, absorb := RestoreParkAfterSideTurn(&state, until, work, check.Add(time.Minute), &endedAt, &restoredAt, false); changed || !absorb || !restoredAt.Equal(check) {
				t.Fatal("a replay should clear the check without rewriting the restore stamp")
			}
		})
	}
}
