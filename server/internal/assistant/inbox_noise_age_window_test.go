package assistant

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inboxage"
)

// #25965: folded noise gets a 24-hour owner review window before the periodic
// sweep files it, instead of the older 7-day activity window.
func TestNoiseCanAgeOutUses24HourReviewWindow(t *testing.T) {
	now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
	cutoff := inboxage.NoiseCutoff(now)
	if want := now.Add(-24 * time.Hour); !cutoff.Equal(want) {
		t.Fatalf("noise cutoff = %v, want %v", cutoff, want)
	}

	mkNoise := func(updatedAt time.Time) *InboxItem {
		return &InboxItem{ID: "noise", Source: "mail", Kind: KindMail, Tier: TierNoise, UpdatedAt: updatedAt}
	}

	// 30h old folded noise is past the review window and has no guards: eligible.
	if !mkNoise(now.Add(-30 * time.Hour)).noiseCanAgeOut(cutoff) {
		t.Fatal("30h-old folded noise should be eligible after the 24h review window")
	}
	// 20h old is still inside the owner review window: must stay open.
	if mkNoise(now.Add(-20 * time.Hour)).noiseCanAgeOut(cutoff) {
		t.Fatal("20h-old folded noise must remain open during the 24h review window")
	}
	// The boundary is strict: exactly 24h old is not before the cutoff.
	if mkNoise(now.Add(-24 * time.Hour)).noiseCanAgeOut(cutoff) {
		t.Fatal("noise exactly at the 24h cutoff should not age out yet (PastCutoff is strict)")
	}
	// Action/FYI/untriaged rows never age via the noise path regardless of age.
	for _, tier := range []string{TierAction, TierFYI, ""} {
		it := mkNoise(now.Add(-30 * time.Hour))
		it.Tier = tier
		if it.noiseCanAgeOut(cutoff) {
			t.Fatalf("tier %q must not be noise-aged", tier)
		}
	}
	// A pending suggestion is a work association that keeps the row open.
	withSuggestion := mkNoise(now.Add(-30 * time.Hour))
	withSuggestion.Suggestion = &InboxSuggestion{Kind: SuggestTodo}
	if withSuggestion.noiseCanAgeOut(cutoff) {
		t.Fatal("noise with a pending suggestion must not age out")
	}
}
