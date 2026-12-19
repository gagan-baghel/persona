package models

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestLosslessEffortKeepsEachPresetOnItsOwnRung(t *testing.T) {
	all := proto.EffortLevels
	for _, tc := range []struct {
		name, was string
		levels    []string
		want      string
	}{
		{"core", "xhigh", all, "xhigh"},                      // kept: the model takes it
		{"core", "", all, "xhigh"},                           // deepest rung
		{"dev", "", all, "high"},                             // middle rung
		{"economy", "", all, "low"},                          // light rung
		{"economy", "max", []string{"low", "medium"}, "low"}, // own level not taken: falls to its rung
		{"core", "", []string{"low", "medium"}, "medium"},    // no deep rung: the deepest one it takes
		{"strong", "", all, "xhigh"},                         // an older name for core
		{"review", "", all, "medium"},                        // a name that says nothing about depth
		{"core", "high", nil, ""},                            // a model that takes no level
	} {
		if got := losslessEffort(tc.name, tc.was, tc.levels); got != tc.want {
			t.Errorf("losslessEffort(%q, %q, %v) = %q, want %q", tc.name, tc.was, tc.levels, got, tc.want)
		}
	}
	if got := losslessEfforts("core", "low", all); got[0] != "low" || len(slices.Compact(slices.Sorted(slices.Values(got)))) != len(got) {
		t.Fatalf("losslessEfforts repeats or reorders the own level: %v", got)
	}
	// core, dev and economy never collapse into one level.
	core, dev, economy := losslessEffort("core", "", all), losslessEffort("dev", "", all), losslessEffort("economy", "", all)
	if core == dev || dev == economy || core == economy {
		t.Fatalf("collapsed levels: core %s, dev %s, economy %s", core, dev, economy)
	}
}

func TestSwitchEffortLevelsNarrowsToTheModelCatalog(t *testing.T) {
	c := &Component{}
	codex := ModelProvider{ID: "launcher.codex", Kind: "launcher", Agent: "codex", Model: "codex-model", Models: []proto.ProviderModel{
		{ID: "codex-model", AllEfforts: []string{"minimal", "low", "high"}},
		{ID: "no-thinking", NoEffort: true},
	}}
	if levels, none := c.switchEffortLevels(t.Context(), codex, ""); none || !slices.Equal(levels, []string{"minimal", "low", "high"}) {
		t.Fatalf("default model levels = %v, %v", levels, none)
	}
	if _, none := c.switchEffortLevels(t.Context(), codex, "no-thinking"); !none {
		t.Fatal("a model that takes no level reports some")
	}
	if levels, _ := c.switchEffortLevels(t.Context(), codex, "unknown"); !slices.Equal(levels, proto.CodexEffortLevels) {
		t.Fatalf("an unknown model gets the agent's words: %v", levels)
	}
}

func TestBalancedPoolIsSeveralPacedCandidates(t *testing.T) {
	two := []TierCandidate{{Launcher: "claude"}, {Launcher: "codex"}}
	if !balancedPool(ModelTier{Candidates: two}) {
		t.Fatal("paced candidates are a pool")
	}
	if balancedPool(ModelTier{Candidates: two, CandidatePolicy: assistantwire.CandidatePolicyOrdered}) || balancedPool(ModelTier{Launcher: "claude"}) {
		t.Fatal("an ordered list or a single launcher is no pool")
	}
}
