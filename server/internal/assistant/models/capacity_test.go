package models

import (
	"math"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// poolSuffix only ever adds a leading separator.
func TestPoolSuffix(t *testing.T) {
	if got := poolSuffix(""); got != "" {
		t.Fatalf("empty note: %q", got)
	}
	if got := poolSuffix("note"); got != "; note" {
		t.Fatalf("suffix: %q", got)
	}
}

// Gap 2: unused windows (used=0%) with nil, zero, or epoch-zero resets_at are valid readings
// rather than unknown, under both pace and ordered policies; used windows or expired past resets stay unknown.
func TestCapacityGap2_UnusedWindowWithoutResetTime(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	zeroTime := time.Time{}
	epochZero := time.Unix(0, 0).UTC()
	pastReal := now.Add(-15 * time.Minute)

	cases := []struct {
		name   string
		policy string
		w      proto.UsageWindow
		wantOK bool
		wantPP float64
	}{
		{"pace 5h nil reset", CandidatePolicyPace, proto.UsageWindow{Label: "5h", WindowMinutes: 300, UsedPercent: 0}, true, 17},
		{"pace 7d nil reset", CandidatePolicyPace, proto.UsageWindow{Label: "7d", WindowMinutes: 10080, UsedPercent: 0}, true, 90.0 / 7},
		{"pace 5h zero time reset", CandidatePolicyPace, proto.UsageWindow{Label: "5h", WindowMinutes: 300, UsedPercent: 0, ResetsAt: &zeroTime}, true, 17},
		{"pace 5h epoch-zero reset", CandidatePolicyPace, proto.UsageWindow{Label: "5h", WindowMinutes: 300, UsedPercent: 0, ResetsAt: &epochZero}, true, 17},
		{"ordered 5h nil reset", CandidatePolicyOrdered, proto.UsageWindow{Label: "5h", WindowMinutes: 300, UsedPercent: 0}, true, 85},
		{"ordered 7d epoch-zero reset", CandidatePolicyOrdered, proto.UsageWindow{Label: "7d", WindowMinutes: 10080, UsedPercent: 0, ResetsAt: &epochZero}, true, 90},
		{"used > 0 with nil reset stays unknown", CandidatePolicyPace, proto.UsageWindow{Label: "5h", WindowMinutes: 300, UsedPercent: 1}, false, 0},
		{"used > 0 with epoch-zero reset stays unknown", CandidatePolicyPace, proto.UsageWindow{Label: "5h", WindowMinutes: 300, UsedPercent: 1, ResetsAt: &epochZero}, false, 0},
		{"used == 0 with real expired reset stays unknown", CandidatePolicyPace, proto.UsageWindow{Label: "5h", WindowMinutes: 300, UsedPercent: 0, ResetsAt: &pastReal}, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pp, _, ok := windowHeadroomFor(tc.w, now, tc.policy)
			if ok != tc.wantOK || (ok && math.Abs(pp-tc.wantPP) > 1e-9) {
				t.Fatalf("windowHeadroomFor = (pp=%.6f, ok=%v), want (pp=%.6f, ok=%v)", pp, ok, tc.wantPP, tc.wantOK)
			}
		})
	}
}
