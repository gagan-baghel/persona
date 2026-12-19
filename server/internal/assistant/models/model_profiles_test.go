package models

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A tier's model goes to the agent as --model and its description is in every snapshot: both are checked on save.
func TestCheckModelTiers(t *testing.T) {
	if CheckTierModel("review", ModelTier{Launcher: "claude", Model: "x;rm"}, nil) == nil || CheckTierModel("review", ModelTier{Launcher: "claude", Model: "gw/model-x[1m]"}, nil) != nil {
		t.Error("checkTierModel")
	}
	for name, tier := range map[string]ModelTier{
		"long description":     {Launcher: "claude", Description: strings.Repeat("长", ModelTierAbout+1)},
		"two-line description": {Launcher: "claude", Description: "one\ntwo"},
	} {
		if err := CheckModelTiers(map[string]ModelTier{"review": tier}); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	tiers := map[string]ModelTier{"review": {Launcher: "claude", Model: "gw/model-x[1m]", Description: "  Code review  "}}
	if err := CheckModelTiers(tiers); err != nil || tiers["review"].Description != "Code review" {
		t.Fatalf("a good tier: %v %+v", err, tiers)
	}
}

// CheckModelProfile and CheckModelTiers accept Codex's minimal/ultra only where the launcher's Agent is Codex:
// a managed launcher's reported Agent, or a built-in name. Claude, a Messages API launcher, and an alias no
// computer reports as Codex keep the strict Claude vocabulary (#25562).
func TestCheckModelProfileEffortVocabulary(t *testing.T) {
	stored := []StoredLauncher{
		{ManagedLauncher: proto.ManagedLauncher{Name: "work", Agent: "codex"}},
		{ManagedLauncher: proto.ManagedLauncher{Name: "cc", Agent: "claude"}},
	}
	effort := func(v string) *string { return &v }
	for _, tc := range []struct {
		name    string
		profile ModelProfile
		ok      bool
	}{
		{"purpose on managed Codex ultra",
			ModelProfile{Purposes: map[string]assistantwire.ModelBinding{"agent.new": {Provider: "launcher.work", Effort: "ultra"}}}, true},
		{"purpose on built-in Codex minimal",
			ModelProfile{Purposes: map[string]assistantwire.ModelBinding{"agent.new": {Provider: "launcher.codex", Effort: "minimal"}}}, true},
		{"purpose on managed Claude ultra",
			ModelProfile{Purposes: map[string]assistantwire.ModelBinding{"agent.new": {Provider: "launcher.cc", Effort: "ultra"}}}, false},
		{"launcher override on Codex minimal",
			ModelProfile{Launchers: map[string]LauncherModels{"work": {Effort: effort("minimal")}}}, true},
		{"launcher override on Claude ultra",
			ModelProfile{Launchers: map[string]LauncherModels{"cc": {Effort: effort("ultra")}}}, false},
		{"tier candidate on managed Codex minimal",
			ModelProfile{Tiers: map[string]ModelTier{"dev": {Candidates: []TierCandidate{{Launcher: "work", Effort: "minimal"}}}}}, true},
		{"tier candidate on managed Claude ultra",
			ModelProfile{Tiers: map[string]ModelTier{"dev": {Candidates: []TierCandidate{{Launcher: "cc", Effort: "ultra"}}}}}, false},
		{"tier candidate on unreported Codex-like alias ultra",
			ModelProfile{Tiers: map[string]ModelTier{"dev": {Candidates: []TierCandidate{{Launcher: "codex-unknown", Effort: "ultra"}}}}}, false},
		{"tier candidate on Codex with an arbitrary effort",
			ModelProfile{Tiers: map[string]ModelTier{"dev": {Candidates: []TierCandidate{{Launcher: "work", Effort: "extreme"}}}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.profile.ID, tc.profile.Name = "coding", "Coding"
			err := CheckModelProfile(&tc.profile, stored)
			if tc.ok && err != nil {
				t.Fatalf("refused: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("accepted an effort the launcher does not take")
			}
		})
	}
}
