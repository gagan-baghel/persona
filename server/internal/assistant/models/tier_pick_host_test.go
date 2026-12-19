package models

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The two tiers Persona seeded under strength names read back under the kind of work, the old name kept as an alias
// and nothing else changed; a tier the user made, and a seeded one whose new name is taken, keep their names (#14700).
func TestSeededTierNamesMigrateWithAliases(t *testing.T) {
	s, _, st := modelService(t)
	ctx := context.Background()
	strong := ModelTier{Launcher: "claude", Model: "test-big", Effort: "high", Speed: "fast", PermissionMode: "plan", Description: "Design"}
	standard := ModelTier{Launcher: "codex", Model: "test-coding", Effort: "medium"}
	bulk := ModelTier{Launcher: "claude", Model: "test-small"}
	storeProfiles(t, st,
		ModelProfile{ID: "performance", Name: "Performance", Tiers: map[string]ModelTier{"strong": strong, "standard": standard, "bulk": bulk}},
		ModelProfile{ID: "economy", Name: "Economy", Tiers: map[string]ModelTier{"standard": standard, "dev": bulk}})
	if err := st.PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: "performance"}); err != nil {
		t.Fatal(err)
	}
	ps, _ := storedTiersL3(t, s)
	perf, econ := ps.Profiles[0].Tiers, ps.Profiles[1].Tiers
	if len(perf) != 3 || !slices.Equal(slices.Sorted(maps.Keys(perf)), []string{"bulk", "core", "dev"}) {
		t.Fatalf("performance tiers: %+v", perf)
	}
	wantCore, wantDev := strong, standard
	wantCore.Aliases, wantDev.Aliases = []string{"strong"}, []string{"standard"}
	if !perf["core"].Equal(wantCore) || !perf["dev"].Equal(wantDev) || !perf["bulk"].Equal(bulk) {
		t.Fatalf("migration changed what the tiers run on: %+v", perf)
	}
	if _, ok := econ["standard"]; !ok || !econ["dev"].Equal(bulk) || len(econ["standard"].Aliases) != 0 {
		t.Fatalf("a seeded tier whose new name is taken was renamed: %+v", econ)
	}
	// The old names keep resolving, to the same launcher and model as before.
	for name, want := range map[string]ModelTier{"strong": strong, "core": strong, "standard": standard, "dev": standard, "bulk": bulk} {
		pick, err := s.PickTierCandidate(ctx, name, TierFacts{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !pick.Tier.Equal(want) || pick.Reason != TierReasonOnly || pick.Of != 1 || pick.Candidate != 0 || len(pick.Checks) != 0 {
			t.Fatalf("%s picked %+v", name, pick)
		}
	}
	if pick, _ := s.PickTierCandidate(ctx, "strong", TierFacts{}); pick.Name != "core" {
		t.Fatalf("an alias did not resolve to its tier's own name: %+v", pick)
	}
	// The next write stores the new names; a read again changes nothing more.
	if _, err := s.SaveModelProfile(ctx, nil, "performance", ProfileActor{Kind: "hub"}, func(p *ModelProfile, _ bool) error {
		p.Description = "saved"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var raw ModelProfiles
	if _, err := st.Setting(ctx, ModelProfilesKey, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw.Profiles[0].Tiers["core"]; !ok || !slices.Equal(raw.Profiles[0].Tiers["core"].Aliases, []string{"strong"}) {
		t.Fatalf("stored after a save: %+v", raw.Profiles[0].Tiers)
	}
}

// An older client's PUT sends a tier's flat fields only: they replace the first candidate, and the other candidates
// and the aliases stay. A body with candidates and aliases says them itself; an empty list clears them.
func TestModelProfilePutMergesOldShapeTiers(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()
	if _, err := s.SaveModelProfile(ctx, nil, "custom", ProfileActor{Kind: "hub"}, func(p *ModelProfile, _ bool) error {
		p.Name = "Custom"
		p.Tiers = map[string]ModelTier{"dev": {Description: "Development",
			Candidates: []TierCandidate{{Launcher: "first", Model: "m-first"}, {Launcher: "second", Model: "m-second"}, {Launcher: "third"}},
			Aliases:    []string{"standard"}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	tier := func() ModelTier {
		t.Helper()
		ps, _ := storedTiersL3(t, s)
		got, ok := tierOfL3(ps, "custom", "dev")
		if !ok {
			t.Fatal("tier dev is gone")
		}
		return got
	}
	if got := tier(); got.Launcher != "first" || got.Model != "m-first" || len(got.Candidates) != 3 {
		t.Fatalf("flat fields do not mirror the first candidate: %+v", got)
	}
	revision := func() int64 { ps, _ := storedTiersL3(t, s); return ps.Revision }
	put := func(tiers string) {
		t.Helper()
		body := `{"revision":` + jsonInt(revision()) + `,"name":"Custom","tiers":` + tiers + `}`
		if r := request(s, http.MethodPut, "/api/v1/model-profiles/custom", body); r.Code != http.StatusOK {
			t.Fatalf("PUT %s: %d %s", tiers, r.Code, r.Body.String())
		}
	}
	put(`{"dev":{"launcher":"replaced","model":"m-new","effort":"high","description":"Development"}}`)
	got := tier()
	want := []TierCandidate{{Launcher: "replaced", Model: "m-new", Effort: "high"}, {Launcher: "second", Model: "m-second"}, {Launcher: "third"}}
	if !slices.Equal(got.Candidates, want) || got.Launcher != "replaced" || got.Effort != "high" || !slices.Equal(got.Aliases, []string{"standard"}) {
		t.Fatalf("old-shape PUT lost candidates or aliases: %+v", got)
	}
	put(`{"dev":{"launcher":"ignored","candidates":[{"launcher":"second"},{"launcher":"replaced","model":"m-new"}],"aliases":["standard","bulk"]}}`)
	got = tier()
	if got.Launcher != "second" || got.Model != "" || len(got.Candidates) != 2 || !slices.Equal(got.Aliases, []string{"standard", "bulk"}) {
		t.Fatalf("new-shape PUT: %+v", got)
	}
	put(`{"dev":{"launcher":"only","candidates":[],"aliases":[]}}`)
	if got = tier(); got.Launcher != "only" || got.Candidates != nil || got.Aliases != nil {
		t.Fatalf("empty lists did not clear: %+v", got)
	}
	// A body that sends seven candidates is refused.
	seven := strings.Repeat(`{"launcher":"x"},`, MaxTierCandidates) + `{"launcher":"x"}`
	body := `{"revision":` + jsonInt(revision()) + `,"name":"Custom","tiers":{"dev":{"launcher":"x","candidates":[` + seven + `]}}}`
	if r := request(s, http.MethodPut, "/api/v1/model-profiles/custom", body); r.Code != http.StatusBadRequest {
		t.Fatalf("seven candidates: %d %s", r.Code, r.Body.String())
	}
}

// A capture gives core and dev their legacy aliases, so stored plans and older clients still resolve them (#15010).
func TestCapturedTiersAnswerToOldNames(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { checkCapturedTierAliases(t, "core", []string{"strong"}) })
	t.Run("roles", func(t *testing.T) { checkCapturedTierAliases(t, "daily", []string{"core", "strong"}) })
}

func checkCapturedTierAliases(t *testing.T, tier string, aliases []string) {
	t.Helper()
	s, _, st := modelService(t)
	if tier == "daily" {
		setCollaborationRoles(t, s, true)
	}
	ctx := context.Background()
	sealed, err := s.SealKey("test-secret-key")
	if err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "current", Model: "test-current",
		BaseURL: "https://example.invalid"}, KeySealed: sealed})
	for id, binding := range map[string]assistantwire.ModelBinding{
		"assistant": {Provider: "launcher.current", Model: "test-chat"},
		"agent.new": {Provider: "launcher.current", Model: "test-agents"},
	} {
		if err := st.PutSetting(ctx, ModelRecordKey(id), ModelRecord{Revision: 3, Binding: binding}); err != nil {
			t.Fatal(err)
		}
	}
	oldNames := func(where string, tiers map[string]ModelTier) {
		t.Helper()
		if !slices.Equal(tiers[tier].Aliases, aliases) || !slices.Equal(tiers["dev"].Aliases, []string{"standard"}) {
			t.Fatalf("%s: tiers do not answer to their older names: %+v", where, tiers)
		}
	}
	resolves := func(where string) {
		t.Helper()
		for name, want := range map[string][2]string{"strong": {tier, "test-chat"}, "standard": {"dev", "test-agents"}} {
			pick, err := s.PickTierCandidate(ctx, name, TierFacts{})
			if err != nil {
				t.Fatalf("%s: %s: %v", where, name, err)
			}
			if pick.Name != want[0] || pick.Tier.Launcher != "current" || pick.Tier.Model != want[1] || pick.Reason != TierReasonOnly {
				t.Fatalf("%s: %s picked %+v", where, name, pick)
			}
		}
	}
	raw := func() ModelProfiles {
		t.Helper()
		var ps ModelProfiles
		if _, err := st.Setting(ctx, ModelProfilesKey, &ps); err != nil {
			t.Fatal(err)
		}
		return ps
	}
	capturedTiers := func() map[string]ModelTier {
		t.Helper()
		for _, p := range raw().Profiles {
			if p.ID == "captured" {
				return p.Tiers
			}
		}
		t.Fatal("no profile captured stored")
		return nil
	}
	capture := func() {
		t.Helper()
		body := `{"revision":` + jsonInt(raw().Revision) + `,"name":"Captured","capture":true}`
		if r := request(s, http.MethodPut, "/api/v1/model-profiles/captured", body); r.Code != http.StatusOK {
			t.Fatalf("capture: %d %s", r.Code, r.Body.String())
		}
	}
	// A capture into a new profile stores the aliases.
	capture()
	tiers := capturedTiers()
	oldNames("captured, as stored", tiers)
	if err := CheckModelTiers(maps.Clone(tiers)); err != nil {
		t.Fatalf("captured tiers fail the save check: %v", err)
	}
	if _, err := s.ApplyModelProfile(ctx, "captured", ProfileActor{Kind: "hub"}); err != nil {
		t.Fatal(err)
	}
	if _, state := storedTiersL3(t, s); state.Active != "captured" {
		t.Fatalf("captured is not in use: %+v", state)
	}
	resolves("captured in use")
	// Recapturing preserves the aliases.
	capture()
	oldNames("recaptured", capturedTiers())
}

// The New Agent form's presets: the profile in use's tiers this machine can start, for the Agents' picker only.
func TestPickerTiers(t *testing.T) {
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{{Name: "claude"}, {Name: "fast", Model: "m-fast"}}
	s := newTestService(t, f)
	get := func(path string) map[string]json.RawMessage {
		t.Helper()
		w := request(s, http.MethodGet, path, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		var out map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := get("/api/v1/machines/server/launchers"); out["tiers"] != nil {
		t.Fatalf("tiers with no profile: %s", out["tiers"])
	}
	putTierProfilesL3(t, s, "economy", map[string]ModelTier{
		"review": {Launcher: "fast", Model: "m-review", Effort: "high", Description: "Code review"},
		"gone":   {Launcher: "deleted"}, // a launcher this machine does not have: never offered
		"quick":  {Launcher: "claude"},
	}, nil)
	out := get("/api/v1/machines/server/launchers")
	var tiers []map[string]string
	if err := json.Unmarshal(out["tiers"], &tiers); err != nil {
		t.Fatal(err)
	}
	if len(tiers) != 2 || tiers[0]["name"] != "quick" || tiers[1]["name"] != "review" || tiers[1]["launcher"] != "fast" ||
		tiers[1]["model"] != "m-review" || tiers[1]["effort"] != "high" || tiers[1]["description"] != "Code review" {
		t.Fatalf("tiers: %s", out["tiers"])
	}
	if string(out["tiers_profile"]) != `{"id":"economy","name":"Economy"}` {
		t.Fatalf("tiers_profile: %s", out["tiers_profile"])
	}
	// Hidden in Model providers, fast still runs (#4661): its tier stays among the presets, though fast leaves the list.
	if err := s.PutSetting(context.Background(), LaunchersHiddenKey, []string{"fast"}); err != nil {
		t.Fatal(err)
	}
	if out := get("/api/v1/machines/server/launchers"); !strings.Contains(string(out["tiers"]), `"review"`) || strings.Contains(string(out["launchers"]), `"fast"`) {
		t.Fatalf("hidden fast: tiers %s launchers %s", out["tiers"], out["launchers"])
	}
	if err := s.PutSetting(context.Background(), LaunchersHiddenKey, []string{}); err != nil {
		t.Fatal(err)
	}
	if out := get("/api/v1/machines/server/launchers?purpose=assistant"); out["tiers"] != nil {
		t.Fatal("the main chat's picker got the Agents' presets")
	}
	putTierProfilesL3(t, s, "", map[string]ModelTier{"quick": {Launcher: "claude"}}, nil)
	if out := get("/api/v1/machines/server/launchers"); out["tiers"] != nil {
		t.Fatalf("tiers after deactivation: %s", out["tiers"])
	}
	setCollaborationRoles(t, s, true)
	if out := get("/api/v1/machines/server/launchers"); !strings.Contains(string(out["tiers"]), `"name":"dev"`) ||
		!strings.Contains(string(out["tiers"]), `"name":"supervise"`) || strings.Contains(string(out["tiers"]), `"name":"quick"`) {
		t.Fatalf("standalone roles after deactivation: %s", out["tiers"])
	}
}
