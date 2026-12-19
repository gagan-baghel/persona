package settings

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestCheckBalancedTierRefusesAPoolThatCannotPace(t *testing.T) {
	on := true
	two := []assistantwire.TierCandidate{{Launcher: "claude"}, {Launcher: "codex"}}
	if err := checkBalancedTier(tierEdit{Tier: "dev", Balanced: &on}, assistantwire.ModelTier{Launcher: "claude", Balanced: true}); err == nil {
		t.Fatal("a balanced pool of one was accepted")
	}
	if err := checkBalancedTier(tierEdit{Tier: "dev", Balanced: &on}, assistantwire.ModelTier{Launcher: "claude", Balanced: true, Candidates: two,
		CandidatePolicy: assistantwire.CandidatePolicyOrdered}); err == nil {
		t.Fatal("an ordered balanced pool was accepted")
	}
	if err := checkBalancedTier(tierEdit{Tier: "dev", Balanced: &on}, assistantwire.ModelTier{Launcher: "claude", Balanced: true, Candidates: two}); err != nil {
		t.Fatalf("a paced pool of two: %v", err)
	}
	// An edit of something else never trips over a tier saved before.
	desc := "x"
	if err := checkBalancedTier(tierEdit{Tier: "dev", Description: &desc}, assistantwire.ModelTier{Launcher: "claude", Balanced: true}); err != nil {
		t.Fatalf("unrelated edit: %v", err)
	}
}
