package models

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// Candidates and aliases are checked on save: at most six candidates, each with a launcher and a valid model, effort,
// speed and permission mode; an alias is a tier name no other tier has or answers to.
func TestTierCandidatesAndAliasesValidation(t *testing.T) {
	ok := map[string]ModelTier{"dev": {Launcher: "claude", Candidates: []TierCandidate{{Launcher: "claude"}, {Launcher: "codex", Effort: "high", Speed: "fast"}},
		Aliases: []string{" standard ", "standard", "bulk"}}, "core": {Launcher: "claude", Aliases: []string{"strong"}}}
	if err := CheckModelTiers(ok); err != nil {
		t.Fatalf("good tiers: %v", err)
	}
	if !slices.Equal(ok["dev"].Aliases, []string{"standard", "bulk"}) {
		t.Fatalf("aliases not normalized: %+v", ok["dev"].Aliases)
	}
	seven := make([]TierCandidate, MaxTierCandidates+1)
	for i := range seven {
		seven[i] = TierCandidate{Launcher: "claude"}
	}
	for name, tiers := range map[string]map[string]ModelTier{
		"too many candidates":   {"dev": {Launcher: "claude", Candidates: seven}},
		"candidate no launcher": {"dev": {Launcher: "claude", Candidates: []TierCandidate{{Launcher: "claude"}, {Model: "m"}}}},
		"candidate bad effort":  {"dev": {Launcher: "claude", Candidates: []TierCandidate{{Launcher: "claude"}, {Launcher: "codex", Effort: "huge"}}}},
		"candidate bad speed":   {"dev": {Launcher: "claude", Candidates: []TierCandidate{{Launcher: "claude"}, {Launcher: "codex", Speed: "warp"}}}},
		"candidate bad mode":    {"dev": {Launcher: "claude", Candidates: []TierCandidate{{Launcher: "claude"}, {Launcher: "codex", PermissionMode: "anything"}}}},
		"candidate no modes":    {"dev": {Launcher: "claude", Candidates: []TierCandidate{{Launcher: "claude"}, {Launcher: "omp", PermissionMode: "plan"}}}},
		"alias is a tier name":  {"dev": {Launcher: "claude", Aliases: []string{"core"}}, "core": {Launcher: "claude"}},
		"alias of two tiers":    {"dev": {Launcher: "claude", Aliases: []string{"old"}}, "core": {Launcher: "claude", Aliases: []string{"old"}}},
		"alias bad form":        {"dev": {Launcher: "claude", Aliases: []string{"Old Name"}}},
	} {
		if err := CheckModelTiers(tiers); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// A model id is held only on the candidates added or changed.
	was := ModelTier{Launcher: "claude", Candidates: []TierCandidate{{Launcher: "claude"}, {Launcher: "codex", Model: "old+model"}}}
	if err := CheckTierModel("dev", was, &was); err != nil {
		t.Fatalf("an unchanged legacy model blocked the save: %v", err)
	}
	changed := ModelTier{Launcher: "claude", Candidates: []TierCandidate{{Launcher: "claude"}, {Launcher: "codex", Model: "new+model"}}}
	if err := CheckTierModel("dev", changed, &was); err == nil || !strings.Contains(err.Error(), "dev #2") {
		t.Fatalf("a changed bad model on candidate 2: %v", err)
	}
}

// renamedTiers pairs a tier an older client renamed with the stored one it replaces: an unchanged first candidate and
// description, or one tier gone and one added with the same non-empty description. Nothing else pairs.
func TestRenamedTiersPairs(t *testing.T) {
	core := ModelTier{Launcher: "first", Model: "m-first", Description: "Core",
		Candidates: []TierCandidate{{Launcher: "first", Model: "m-first"}, {Launcher: "second"}}, Aliases: []string{"strong"}}
	dev := ModelTier{Launcher: "codex", Description: "Dev", Aliases: []string{"standard"}}
	flat := func(t ModelTier) ModelTier {
		return ModelTier{Launcher: t.Launcher, Model: t.Model, Description: t.Description}
	}
	for _, tc := range []struct {
		name    string
		was, in map[string]ModelTier
		want    map[string]string
	}{
		{"exact rename", map[string]ModelTier{"core": core}, map[string]ModelTier{"lead": flat(core)}, map[string]string{"lead": "core"}},
		{"rename and edit, same description", map[string]ModelTier{"core": core},
			map[string]ModelTier{"lead": {Launcher: "other", Description: "Core"}}, map[string]string{"lead": "core"}},
		{"same first candidate, other description", map[string]ModelTier{"core": core},
			map[string]ModelTier{"review": {Launcher: "first", Model: "m-first", Description: "Review"}}, map[string]string{}},
		{"same first candidate, no description", map[string]ModelTier{"core": {Launcher: "first", Aliases: []string{"strong"}}},
			map[string]ModelTier{"review": {Launcher: "first"}}, map[string]string{"review": "core"}},
		{"changed, no description", map[string]ModelTier{"core": {Launcher: "first", Aliases: []string{"strong"}}},
			map[string]ModelTier{"review": {Launcher: "other"}}, map[string]string{}},
		{"nothing shared", map[string]ModelTier{"core": core}, map[string]ModelTier{"fresh": {Launcher: "x", Description: "Other"}}, map[string]string{}},
		{"new shape is never paired", map[string]ModelTier{"core": core},
			map[string]ModelTier{"lead": {Launcher: "first", Model: "m-first", Description: "Core", Aliases: []string{}}}, map[string]string{}},
		{"kept name is not a rename", map[string]ModelTier{"core": core, "dev": dev},
			map[string]ModelTier{"core": flat(core), "lead": flat(dev)}, map[string]string{"lead": "dev"}},
		{"two renames, each by its own fields", map[string]ModelTier{"core": core, "dev": dev},
			map[string]ModelTier{"x": flat(core), "y": flat(dev)}, map[string]string{"x": "core", "y": "dev"}},
		{"two added, two gone, nothing equal", map[string]ModelTier{"core": core, "dev": dev},
			map[string]ModelTier{"x": {Launcher: "c", Description: "Core"}, "y": {Launcher: "d", Description: "Dev"}}, map[string]string{}},
		{"two added equal to one gone: the first takes it", map[string]ModelTier{"core": core},
			map[string]ModelTier{"a": flat(core), "b": flat(core)}, map[string]string{"a": "core"}},
	} {
		if got := renamedTiers(tc.was, tc.in); !maps.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
