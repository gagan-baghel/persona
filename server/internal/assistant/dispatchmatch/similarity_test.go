package dispatchmatch

import (
	"encoding/json"
	"testing"
)

func TestVerifySimilarityMatchRequiresGroundedEvidence(t *testing.T) {
	candidates := []SimilarityCandidate{NewSimilarityCandidate("first", "Fix the landscape crash on login", "")}
	for _, tt := range []struct {
		name             string
		choice           int
		proposedEvidence string
		existingEvidence string
		matched          bool
	}{
		{"grounded", 1, "landscape login crash", "landscape crash on login", true},
		{"weak", 0, "", "", false},
		{"out of range", 2, "landscape login crash", "landscape crash on login", false},
		{"invented", 1, "unrelated work", "landscape crash on login", false},
		{"too short", 1, "the", "the", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			id, found := VerifySimilarityMatch("Reproduce the landscape login crash", candidates, tt.choice, tt.proposedEvidence, tt.existingEvidence)
			if found != tt.matched || found && id != "first" {
				t.Fatalf("got %q, found=%t, want matched=%t", id, found, tt.matched)
			}
		})
	}
}

func TestMarshalSimilarityInputNumbersCandidates(t *testing.T) {
	raw := MarshalSimilarityInput("Reproduce login crash", []SimilarityCandidate{
		NewSimilarityCandidate("first", "Fix login crash", "rotated phone"),
		NewSimilarityCandidate("second", "Billing cleanup", ""),
	})
	var got struct {
		Proposed   string             `json:"proposed"`
		Candidates []similarityChoice `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Proposed != "Reproduce login crash" || len(got.Candidates) != 2 ||
		got.Candidates[0].Number != 1 || got.Candidates[0].Text != "Fix login crash\nrotated phone" ||
		got.Candidates[1].Number != 2 || got.Candidates[1].Text != "Billing cleanup\n" {
		t.Fatalf("unexpected payload: %+v", got)
	}
}
