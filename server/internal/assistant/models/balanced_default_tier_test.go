package models

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestBalancedDefaultTierNeedsAMarkedPacedPool(t *testing.T) {
	two := []TierCandidate{{Launcher: "claude"}, {Launcher: "codex"}}
	for _, tc := range []struct {
		name  string
		tiers map[string]ModelTier
		want  string
	}{
		{"no balanced tier: starts as before", map[string]ModelTier{"dev": {Launcher: "claude", Candidates: two}}, ""},
		{"one candidate is no pool", map[string]ModelTier{"dev": {Launcher: "claude", Balanced: true}}, ""},
		{"ordered is no pool", map[string]ModelTier{"dev": {Launcher: "claude", Candidates: two, Balanced: true, CandidatePolicy: assistantwire.CandidatePolicyOrdered}}, ""},
		{"only development is balanced", map[string]ModelTier{
			"core": {Launcher: "claude", Model: "claude-opus-5-5"},
			"dev":  {Launcher: "claude", Candidates: two, Balanced: true},
		}, "dev"},
		{"dev comes first", map[string]ModelTier{
			"core": {Launcher: "claude", Candidates: two, Balanced: true}, "dev": {Launcher: "claude", Candidates: two, Balanced: true}}, "dev"},
		{"any other in name order", map[string]ModelTier{
			"zeta": {Launcher: "claude", Candidates: two, Balanced: true}, "alpha": {Launcher: "claude", Candidates: two, Balanced: true}}, "alpha"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := balancedDefaultTierOf(&ModelProfile{ID: "p", Tiers: tc.tiers}); got != tc.want {
				t.Fatalf("balancedDefaultTierOf = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAutoBalancedPresetLeavesAChosenStartAlone(t *testing.T) {
	c := &Component{}
	// With no active profile the component never reads one: every case below must return "" before or at that read.
	for name, draft := range map[string]assistantwire.LaunchDraftInput{
		"preset": {Preset: "core"}, "launcher": {Launcher: "codex"}, "model": {Model: "m"}, "runtime": {Runtime: "r"}, "channel": {Channel: "c"},
	} {
		if got := c.autoBalancedPreset(t.Context(), LaunchResolveReq{}, draft, assistantwire.LaunchDefaultsInput{}); got != "" {
			t.Fatalf("%s: autoBalancedPreset = %q", name, got)
		}
	}
	if got := c.autoBalancedPreset(t.Context(), LaunchResolveReq{}, assistantwire.LaunchDraftInput{}, assistantwire.LaunchDefaultsInput{Launcher: "claude"}); got != "" {
		t.Fatalf("space launcher: %q", got)
	}
	if got := c.autoBalancedPreset(t.Context(), LaunchResolveReq{SkipModelDefaults: true}, assistantwire.LaunchDraftInput{}, assistantwire.LaunchDefaultsInput{}); got != "" {
		t.Fatalf("skipped defaults: %q", got)
	}
	if got := c.autoBalancedPreset(t.Context(), LaunchResolveReq{}, assistantwire.LaunchDraftInput{ReadonlyWork: true}, assistantwire.LaunchDefaultsInput{}); got != "" {
		t.Fatalf("read-only side start: %q", got)
	}
}

func TestBalancedFairPoolLetsEveryFamilyCompete(t *testing.T) {
	low := candidateHeadroom{Known: true, H: 0.02}
	high := candidateHeadroom{Known: true, H: 0.4}
	in := []ScoreInput{
		{Index: 0, Launcher: "claude", Agent: "claude", Model: "claude-a", Usable: true, Headroom: low},
		{Index: 1, Launcher: "codex", Agent: "codex", Model: "codex-a", Usable: true, Headroom: high},
	}
	guarded := ScoreCandidatesWithOptions(in, CandidateStats{}, CandidatePolicyPace, ScoreOptions{CodexFallbackOnly: true, PreferReplacementOrder: true})
	if guarded.Index != 0 {
		t.Fatalf("an ordinary tier keeps Codex as the fallback: %+v", guarded)
	}
	fair := ScoreCandidatesWithOptions(in, CandidateStats{}, CandidatePolicyPace, ScoreOptions{CodexFallbackOnly: true, PreferReplacementOrder: true, BalancedFairPool: true})
	if fair.Index != 1 {
		t.Fatalf("a balanced pool takes the family with the most headroom: %+v", fair)
	}
	// A candidate with no quota window takes the overflow: a windowed one with headroom left goes first.
	payg := []ScoreInput{
		{Index: 0, Launcher: "api", Agent: "claude", Model: "api-a", Usable: true},
		{Index: 1, Launcher: "claude", Agent: "claude", Model: "claude-a", Usable: true, Headroom: high},
	}
	if got := ScoreCandidatesWithOptions(payg, CandidateStats{}, CandidatePolicyPace, ScoreOptions{BalancedFairPool: true}); got.Index != 1 {
		t.Fatalf("windowless candidate is not overflow: %+v", got)
	}
}

func TestSwitchAllTreatsAMarkedTierAsAPool(t *testing.T) {
	if !balancedPool(ModelTier{Launcher: "claude", Balanced: true}) {
		t.Fatal("a balanced tier is kept by Switch all like a paced pool")
	}
	if strings.TrimSpace(Mc("en", "switch_skip_balanced_kept")) == "" {
		t.Fatal("missing skip text")
	}
}

func TestMergeTierInputKeepsBalancedForAnOlderClient(t *testing.T) {
	two := []TierCandidate{{Launcher: "claude"}, {Launcher: "codex"}}
	was := map[string]ModelTier{"dev": {Launcher: "claude", Candidates: two, Balanced: true}}
	in := map[string]ModelTier{"dev": {Launcher: "claude", Candidates: two}}
	if got := mergeTierInput(was, in, map[string]map[string]json.RawMessage{"dev": {"launcher": nil, "candidates": nil}}); !got["dev"].Balanced {
		t.Fatal("a PUT that does not send balanced dropped the pool")
	}
	if got := mergeTierInput(was, in, map[string]map[string]json.RawMessage{"dev": {"balanced": json.RawMessage("false")}}); got["dev"].Balanced {
		t.Fatal("a PUT that sends balanced: false kept the pool")
	}
}

func TestATierWithoutBalancedSavesAsBefore(t *testing.T) {
	b, err := json.Marshal(ModelTier{Launcher: "claude", Candidates: []TierCandidate{{Launcher: "claude"}, {Launcher: "codex"}}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "balanced") {
		t.Fatalf("an unmarked tier gained a field: %s", b)
	}
}
