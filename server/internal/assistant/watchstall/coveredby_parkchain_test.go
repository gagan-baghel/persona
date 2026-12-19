package watchstall

import (
	"testing"
	"time"
)

// reparkChain builds the incident shape: a long stretch of repeatedly re-parked
// reviews whose newest entry is recent. Every step is a parked verdict even
// though the ledger closes one park and opens the next each time.
func reparkChain(now time.Time) []ParkStep {
	return []ParkStep{
		NewParkStep(now.Add(-6*time.Hour), true),
		NewParkStep(now.Add(-5*time.Hour-50*time.Minute), true),
		NewParkStep(now.Add(-3*time.Hour), true),
		NewParkStep(now.Add(-90*time.Minute), true),
		NewParkStep(now.Add(-10*time.Minute), true),
	}
}

func TestContinuousParkStartAcrossReparks(t *testing.T) {
	now := fixedNow()
	chain := reparkChain(now)
	want := now.Add(-6 * time.Hour)
	got := ContinuousParkStart(chain)
	if !got.Equal(want) {
		t.Fatalf("chain start = %v, want oldest parked review %v (reparks must not reset the clock)", got, want)
	}
}

func TestContinuousParkStartBrokenByOtherVerdict(t *testing.T) {
	now := fixedNow()
	// A real non-parked review breaks the run; only the trailing parked run counts.
	steps := []ParkStep{
		NewParkStep(now.Add(-6*time.Hour), true),
		NewParkStep(now.Add(-5*time.Hour), true),
		NewParkStep(now.Add(-4*time.Hour), false), // rework / pending / decision
		NewParkStep(now.Add(-90*time.Minute), true),
		NewParkStep(now.Add(-10*time.Minute), true),
	}
	want := now.Add(-90 * time.Minute)
	if got := ContinuousParkStart(steps); !got.Equal(want) {
		t.Fatalf("broken chain start = %v, want %v", got, want)
	}
}

func TestContinuousParkStartSilentWhenNotParkedNow(t *testing.T) {
	now := fixedNow()
	steps := []ParkStep{
		NewParkStep(now.Add(-6*time.Hour), true),
		NewParkStep(now.Add(-10*time.Minute), false),
	}
	if got := ContinuousParkStart(steps); !got.IsZero() {
		t.Fatalf("a non-parked latest review must yield no park anchor, got %v", got)
	}
	if got := ContinuousParkStart(nil); !got.IsZero() {
		t.Fatalf("empty chain must yield zero, got %v", got)
	}
}

func TestHealthFireChainAnchorSurvivesFreshRepark(t *testing.T) {
	// The F4 regression: the newest park review is only 10 minutes old, but the
	// unbroken parked stretch started 6h ago. Anchoring at the newest review
	// would postpone the health revisit forever under high-frequency re-parks.
	now := fixedNow()
	chainStart := ContinuousParkStart(reparkChain(now))
	fire, reason, episode := HealthFire(now.Add(-time.Minute), chainStart, now, true, false, DefaultHealthAfter)
	if !fire || reason != ReasonLongPark {
		t.Fatalf("long repark chain must fire: fire=%v reason=%q", fire, reason)
	}
	if !episode.Equal(chainStart) {
		t.Fatalf("episode = %v, want the chain start %v", episode, chainStart)
	}
}
