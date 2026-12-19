package inboxage

import (
	"testing"
	"time"
)

func TestNoiseCutoffIs24HourReviewWindow(t *testing.T) {
	now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
	got := NoiseCutoff(now)
	want := now.Add(-NoiseReviewWindow)
	if !got.Equal(want) {
		t.Fatalf("NoiseCutoff = %v, want %v", got, want)
	}
	if NoiseReviewWindow != 24*time.Hour {
		t.Fatalf("NoiseReviewWindow = %v, want 24h (#25965 review window)", NoiseReviewWindow)
	}
	// A folded noise row 30h old is past the 24h review cutoff and eligible;
	// one 20h old is still inside the owner review window.
	old := Candidate{updatedAt: now.Add(-30 * time.Hour), noise: true, folded: true}
	if !old.Eligible(NoiseCutoff(now)) {
		t.Fatal("30h-old folded noise should be eligible for auto-filing after the 24h window")
	}
	recent := Candidate{updatedAt: now.Add(-20 * time.Hour), noise: true, folded: true}
	if recent.Eligible(NoiseCutoff(now)) {
		t.Fatal("20h-old folded noise must stay open inside the 24h review window")
	}
}
