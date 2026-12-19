package models

import (
	"math"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Defect 2: an unused window with no reset time is one that has just reset; a used one without a reset stays unknown.
func TestWindowHeadroomUnusedWithoutReset(t *testing.T) {
	now := time.Date(2026, 11, 26, 7, 35, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		w    proto.UsageWindow
		ok   bool
		pp   float64
	}{
		{"5h unused, no reset: the start share", proto.UsageWindow{Label: "5h", WindowMinutes: 300}, true, 17},
		{"7d unused, no reset: the start share", proto.UsageWindow{Label: "7d", WindowMinutes: 10080}, true, 90.0 / 7},
		{"used, no reset: unknown", proto.UsageWindow{Label: "5h", WindowMinutes: 300, UsedPercent: 0.5}, false, 0},
		{"no length: unknown", proto.UsageWindow{}, false, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			pp, _, ok := windowHeadroom(c.w, now)
			if ok != c.ok || math.Abs(pp-c.pp) > 1e-9 {
				t.Fatalf("pp %v ok %v, want %v %v", pp, ok, c.pp, c.ok)
			}
		})
	}
}

// Defect 4: one sample on another candidate no longer locks an untried one out.
func TestUntriedCandidateIsNotLockedOut(t *testing.T) {
	tried := CandidateStats{N: 1, MinutesP50: 110, FirstPass: 1}
	in := []ScoreInput{
		{Index: 0, Launcher: "a", Model: "m", Usable: true},
		{Index: 1, Launcher: "b", Model: "m", Usable: true, Stats: tried},
	}
	got := ScoreCandidates(in, tried, CandidatePolicyPace)
	// 0: T = 110, FP = 1, no κ term → 110. 1: 110 + 0.5 × 110 / √2 = 148.89.
	if got.Index != 0 || got.Reason != DispatchFirst || *got.Scores[0].Score != 110 || *got.Scores[1].Score != 148.89 {
		t.Fatalf("chose %d (%s): %+v", got.Index, got.Reason, got.Scores)
	}
	// Once tried, fewer samples cost more again.
	if p1, p8 := ShortagePenalty(1, 100), ShortagePenalty(8, 100); p1 <= p8 || p8 <= 0 || ShortagePenalty(0, 100) != 0 {
		t.Fatalf("penalties n=1 %v, n=8 %v", p1, p8)
	}
}
