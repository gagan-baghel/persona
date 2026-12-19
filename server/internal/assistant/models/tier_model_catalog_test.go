package models

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func tierCatalogService(t *testing.T, modelList map[string][]proto.AgentModel) (*Component, *serviceHost) {
	t.Helper()
	s, f := pickerServiceL2(t, map[string]ModelTier{
		"dev": {Launcher: "fast", Model: "m0", Candidates: []TierCandidate{
			{Launcher: "fast", Model: "m0"}, {Launcher: "claude", Model: "m1"},
		}},
	})
	f.agentModels = modelList
	return s, f
}

func TestTierCandidatesUseNonEmptyModelCatalogs(t *testing.T) {
	t.Run("a removed first model falls through to the next candidate", func(t *testing.T) {
		s, _ := tierCatalogService(t, map[string][]proto.AgentModel{
			"fast":   {{ID: "m0-removed"}},
			"claude": {{ID: "m1"}},
		})
		pick, err := s.PickTierCandidate(context.Background(), "dev", TierFacts{Machine: "server"})
		if err != nil {
			t.Fatal(err)
		}
		if pick.Candidate != 1 || pick.Tier.Launcher != "claude" || pick.Tier.Model != "m1" ||
			!pick.Checks[0].ModelRejected || pick.Checks[0].Available || !pick.Checks[1].Available {
			t.Fatalf("pick: %+v", pick)
		}
	})

	t.Run("an alias is accepted under the launcher's resolved spelling", func(t *testing.T) {
		s, f := pickerServiceL2(t, map[string]ModelTier{
			"dev": {Launcher: "fast", Model: "m0[1m]", Candidates: []TierCandidate{
				{Launcher: "fast", Model: "m0[1m]"}, {Launcher: "claude", Model: "m1"},
			}},
		})
		f.agentModels = map[string][]proto.AgentModel{"fast": {{ID: "m0"}}, "claude": {{ID: "m1"}}}
		pick, err := s.PickTierCandidate(context.Background(), "dev", TierFacts{Machine: "server"})
		if err != nil {
			t.Fatal(err)
		}
		if pick.Candidate != 0 || pick.Tier.Model != "m0" {
			t.Fatalf("pick: %+v", pick)
		}
	})

	t.Run("an empty catalog stays unknown", func(t *testing.T) {
		s, _ := tierCatalogService(t, nil)
		pick, err := s.PickTierCandidate(context.Background(), "dev", TierFacts{Machine: "server"})
		if err != nil {
			t.Fatal(err)
		}
		if pick.Candidate != 0 || pick.Checks[0].ModelRejected {
			t.Fatalf("an unknown catalog became proof of removal: %+v", pick)
		}
	})

	t.Run("all configured models rejected gives a diagnostic", func(t *testing.T) {
		s, _ := tierCatalogService(t, map[string][]proto.AgentModel{
			"fast":   {{ID: "other"}},
			"claude": {{ID: "another"}},
		})
		_, err := s.PickTierCandidate(context.Background(), "dev", TierFacts{Machine: "server"})
		if err == nil || !strings.Contains(err.Error(), "dev") || !strings.Contains(err.Error(), "fast/m0") ||
			!strings.Contains(err.Error(), "claude/m1") {
			t.Fatalf("diagnostic: %v", err)
		}
	})

	t.Run("a catalog refusal never falls back to the unlisted model", func(t *testing.T) {
		s, f := tierCatalogService(t, map[string][]proto.AgentModel{
			"fast": {{ID: "other"}},
		})
		f.launcherList = []proto.Launcher{{Name: "fast"}} // claude is absent: its refusal is health, not a catalog
		pick, err := s.PickTierCandidate(context.Background(), "dev", TierFacts{Machine: "server"})
		if err != nil {
			t.Fatal(err)
		}
		if pick.Candidate != 1 || !pick.Checks[0].ModelRejected || pick.Checks[1].ModelRejected {
			t.Fatalf("mixed exhaustion selected a refused model: %+v", pick)
		}
	})
}

func TestTierExplicitOverridesBeforeModelValidation(t *testing.T) {
	s, _ := tierCatalogService(t, map[string][]proto.AgentModel{
		"fast": {{ID: "canonical"}},
	})

	r, pick, err := testResolveL2(s, context.Background(), assistantwire.LaunchDraftInput{Machine: "server", Preset: "dev", Model: "canonical"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Model != "canonical" || pick == nil || pick.Candidate != 0 {
		t.Fatalf("explicit model was not applied through the catalog check: %+v %+v", r, pick)
	}

	r, pick, err = testResolveL2(s, context.Background(), assistantwire.LaunchDraftInput{Machine: "server", Preset: "dev", Launcher: "other", Model: "not-catalogued"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if pick != nil || r.LegacyLauncher != "other" || r.Model != "not-catalogued" {
		t.Fatalf("an explicit launcher did not bypass the tier: %+v %+v", r, pick)
	}
}

func TestTierGivesNothingLeavesTheCallersModelAlone(t *testing.T) {
	s, _ := pickerServiceL2(t, map[string]ModelTier{
		"dev": {Launcher: "fast", Model: "m0", Candidates: []TierCandidate{
			{Launcher: "fast", Model: "m0"}, {Launcher: "claude", Model: "m1"},
		}},
	})
	s.tierRank = func(context.Context, TierRankInput) (int, string, bool) { return 1, "score", true }
	r, _, err := testResolveL2(s, context.Background(), assistantwire.LaunchDraftInput{Machine: "server", Preset: "dev", Launcher: "fast", Model: "m0[1m]"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if r.LegacyLauncher != "fast" || r.Model != "m0[1m]" || r.Effort != "" || r.Speed != "standard" {
		t.Fatalf("a tier that gives nothing changed the caller's fields: %+v", r)
	}
}

func TestTierContinuationKeepsItsCandidateWhenAlternativesAreRejected(t *testing.T) {
	s, _ := tierCatalogService(t, map[string][]proto.AgentModel{
		"fast":   {{ID: "m0"}},
		"claude": {{ID: "other"}},
	})
	keep := &TierKeep{Prev: TaskDispatch{Tier: "dev", Candidate: 0, Of: 2, Launcher: "fast", Model: "m0", Reason: DispatchFirst}, Rework: 2}
	pick, err := s.PickTierCandidate(context.Background(), "dev", TierFacts{Machine: "server", Keep: keep})
	if err != nil {
		t.Fatal(err)
	}
	if pick.Candidate != 0 || pick.Reason != DispatchKept || pick.Tier.Model != "m0" ||
		pick.Args["no_alternative"] != true {
		t.Fatalf("continuation did not keep its usable candidate: %+v", pick)
	}
}

func TestTierContinuationMatchesAResolvedModelSpelling(t *testing.T) {
	s, f := pickerServiceL2(t, map[string]ModelTier{
		"dev": {Launcher: "fast", Model: "m0[1m]", Candidates: []TierCandidate{
			{Launcher: "fast", Model: "m0[1m]"}, {Launcher: "claude", Model: "m1"},
		}},
	})
	f.agentModels = map[string][]proto.AgentModel{"fast": {{ID: "m0"}}, "claude": {{ID: "m1"}}}
	keep := &TierKeep{Prev: TaskDispatch{Tier: "dev", Candidate: 0, Of: 2, Launcher: "fast", Model: "m0", Reason: DispatchFirst}}
	pick, err := s.PickTierCandidate(context.Background(), "dev", TierFacts{Machine: "server", Keep: keep})
	if err != nil {
		t.Fatal(err)
	}
	if pick.Candidate != 0 || pick.Reason != DispatchKept || pick.Tier.Model != "m0" {
		t.Fatalf("a resolved spelling stopped the continuation from keeping its candidate: %+v", pick)
	}
}
