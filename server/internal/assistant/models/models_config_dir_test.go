package models

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The profile the main chat's new conversations start in (#4633): only the assistant offers it, private is stored as
// none, a provider change keeps it, and the main chat's other uses inherit it.
func TestModelConfigDirIsOfferedAndPatchedOnlyForTheAssistant(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()
	r := modelRequest(s, "GET", "", "")
	var list struct {
		Purposes []ModelPurpose `json:"purposes"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	for _, p := range list.Purposes {
		want := p.ID == "assistant"
		if got := slices.Equal(p.ConfigDirs, []string{"private", "legacy"}) && slices.Contains(p.Fields, "config_dir"); got != want {
			t.Fatalf("%s: config_dirs %v fields %v", p.ID, p.ConfigDirs, p.Fields)
		}
	}
	for _, c := range []struct {
		id, body string
		code     int
	}{
		{"agent.new", `{"revision":0,"config_dir":"legacy"}`, 400},
		{"kb", `{"revision":0,"config_dir":"legacy"}`, 400},
		{"assistant", `{"revision":0,"config_dir":"~/.claude"}`, 400},
		{"assistant", `{"revision":0,"config_dir":""}`, 400},
		{"assistant", `{"revision":0,"config_dir":"legacy"}`, 200},
		{"assistant", `{"revision":1,"provider":"launcher.claude"}`, 200}, // a provider change keeps the profile
	} {
		if r := modelRequest(s, "PATCH", c.id, c.body); r.Code != c.code {
			t.Fatalf("%s %s: %d %s", c.id, c.body, r.Code, r.Body.String())
		}
	}
	for _, id := range []string{"assistant", "schedule"} {
		if b, err := s.ResolveModel(ctx, id); err != nil || b.ConfigDir != AssistantConfigDirLegacy {
			t.Fatalf("%s: %+v %v", id, b, err)
		}
	}
	if b, _ := s.ResolveModel(ctx, "agent.new"); b.ConfigDir != "" {
		t.Fatalf("Agents took the main chat's profile: %+v", b)
	}
	// A use of the main chat given a provider of its own (a scheduled task's) keeps the inherited profile.
	if b := MergeModel(assistantwire.ModelBinding{Provider: "launcher.claude", ConfigDir: AssistantConfigDirLegacy}, assistantwire.ModelBinding{Provider: "launcher.gw"}); b.ConfigDir != AssistantConfigDirLegacy {
		t.Fatalf("a provider change dropped the profile: %+v", b)
	}
	if r := modelRequest(s, "PATCH", "assistant", `{"revision":2,"config_dir":"private"}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if rec, _ := s.ModelRecord(ctx, "assistant"); rec.Binding.ConfigDir != "" {
		t.Fatalf("private is stored as none: %+v", rec.Binding)
	}
	if r := modelRequest(s, "PATCH", "assistant", `{"revision":3,"config_dir":"legacy"}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if r := modelRequest(s, "PATCH", "assistant", `{"revision":4,"config_dir":null}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if b, _ := s.ResolveModel(ctx, "assistant"); b.ConfigDir != "" {
		t.Fatalf("config_dir not cleared: %+v", b)
	}
}

// A message never carries the profile, and choosing one restarts no process: it is not in the execution fingerprint.
func TestModelConfigDirIsNotSentWithMessagesNorFingerprinted(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()
	apply := func() map[string]any {
		t.Helper()
		p := map[string]any{}
		if err := s.ApplyModel(ctx, "assistant", p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	before := apply()
	setModel(t, s, "assistant", assistantwire.ModelBinding{ConfigDir: AssistantConfigDirLegacy})
	after := apply()
	if _, set := after["config_dir"]; set {
		t.Fatalf("a message carried the profile: %+v", after)
	}
	if after["model_fingerprint"] != before["model_fingerprint"] {
		t.Fatal("choosing a profile changed the fingerprint")
	}
	fp, err := s.ModelFingerprint(ctx, "assistant")
	if err != nil {
		t.Fatal(err)
	}
	setModel(t, s, "assistant", assistantwire.ModelBinding{})
	if again, _ := s.ModelFingerprint(ctx, "assistant"); again != fp {
		t.Fatal("the binding fingerprint follows the profile")
	}
}

// Switching to a model profile and back keeps the main chat's profile choice, as it keeps its runtime, including one
// made between the switch and the rollback; a model profile cannot set one.
func TestModelProfileSwitchKeepsTheMainChatsConfigDir(t *testing.T) {
	s, _, st := modelService(t)
	ctx := context.Background()
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: "https://gw.example", Model: "m1"}})
	setSettings(t, s, func(p *rootSettings) { p.Launcher = "gw" })
	original := assistantwire.ModelBinding{Provider: "launcher.gw", Model: "test-chat", ConfigDir: AssistantConfigDirLegacy}
	setModel(t, s, "assistant", original)
	storeProfiles(t, st, ModelProfile{ID: "economy", Name: "Economy", Purposes: map[string]assistantwire.ModelBinding{"assistant": {Model: "test-selected"}}})
	by := ProfileActor{Kind: "device", Name: "Test device"}
	if _, err := s.ApplyModelProfile(ctx, "economy", by); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.ModelRecord(ctx, "assistant"); r.Binding != (assistantwire.ModelBinding{Provider: "launcher.gw", Model: "test-selected", ConfigDir: AssistantConfigDirLegacy}) {
		t.Fatalf("switch lost the profile choice: %+v", r.Binding)
	}
	setModel(t, s, "assistant", assistantwire.ModelBinding{Model: "test-selected"}) // back to Persona's own profile since the switch
	if _, err := s.RollbackModelProfile(ctx, by); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.ModelRecord(ctx, "assistant"); r.Binding != (assistantwire.ModelBinding{Provider: "launcher.gw", Model: "test-chat"}) {
		t.Fatalf("rollback did not keep the choice made since the switch: %+v", r.Binding)
	}
	p := ModelProfile{ID: "own", Name: "Own", Purposes: map[string]assistantwire.ModelBinding{"assistant": {ConfigDir: AssistantConfigDirLegacy}}}
	if err := CheckModelProfile(&p, nil); err == nil {
		t.Fatal("a model profile set the main chat's profile")
	}
}

// A model profile stored holding a config_dir (written past checkModelProfile, which refuses one) is read without it:
// it shows no change it cannot make, switching to it and rolling it back keep the main chat's choice, current and
// made since the switch, and an edit saves it clean.
func TestStoredModelProfileConfigDirIsNotTheProfiles(t *testing.T) {
	s, _, st := modelService(t)
	ctx := context.Background()
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: "https://gw.example", Model: "m1"}})
	setSettings(t, s, func(p *rootSettings) { p.Launcher = "gw" })
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.gw", Model: "test-chat"}) // Persona's own profile
	storeProfiles(t, st,
		ModelProfile{ID: "economy", Name: "Economy", Purposes: map[string]assistantwire.ModelBinding{"assistant": {Model: "test-selected", ConfigDir: AssistantConfigDirLegacy}}},
		ModelProfile{ID: "same", Name: "Same", Purposes: map[string]assistantwire.ModelBinding{"assistant": {Provider: "launcher.gw", Model: "test-chat", ConfigDir: AssistantConfigDirLegacy}}})
	for _, p := range profilesOf(t, s).Profiles {
		if p.Purposes["assistant"].ConfigDir != "" {
			t.Fatalf("%s is shown with the main chat's profile: %+v", p.ID, p.Purposes)
		}
		if p.ID == "same" && len(p.Changes) > 0 {
			t.Fatalf("a profile differing in config_dir alone shows changes: %v", p.Changes)
		}
	}
	by := ProfileActor{Kind: "device", Name: "Test device"}
	if _, err := s.ApplyModelProfile(ctx, "economy", by); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.ModelRecord(ctx, "assistant"); r.Binding != (assistantwire.ModelBinding{Provider: "launcher.gw", Model: "test-selected"}) {
		t.Fatalf("switch took the stored profile's config_dir: %+v", r.Binding)
	}
	setModel(t, s, "assistant", assistantwire.ModelBinding{Model: "test-selected", ConfigDir: AssistantConfigDirLegacy}) // chosen since the switch
	if _, err := s.RollbackModelProfile(ctx, by); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.ModelRecord(ctx, "assistant"); r.Binding != (assistantwire.ModelBinding{Provider: "launcher.gw", Model: "test-chat", ConfigDir: AssistantConfigDirLegacy}) {
		t.Fatalf("rollback did not keep the choice made since the switch: %+v", r.Binding)
	}
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.gw", Model: "test-chat"}) // and back to Persona's own
	if sw, err := s.ApplyModelProfile(ctx, "same", by); err != nil {
		t.Fatal(err)
	} else if slices.Contains(sw.Changed, "assistant") {
		t.Fatalf("switching to a profile differing in config_dir alone changed the main chat: %v", sw.Changed)
	}
	if r, _ := s.ModelRecord(ctx, "assistant"); r.Binding != (assistantwire.ModelBinding{Provider: "launcher.gw", Model: "test-chat"}) {
		t.Fatalf("switch took the stored profile's config_dir: %+v", r.Binding)
	}
	if _, err := s.SaveModelProfile(ctx, nil, "economy", by, func(p *ModelProfile, _ bool) error { p.Name = "Cheap"; return nil }); err != nil {
		t.Fatalf("a stored profile holding a config_dir cannot be edited: %v", err)
	}
	var stored ModelProfiles
	if _, err := st.Setting(ctx, ModelProfilesKey, &stored); err != nil {
		t.Fatal(err)
	}
	for _, p := range stored.Profiles {
		if p.ID == "economy" && p.Purposes["assistant"].ConfigDir != "" {
			t.Fatalf("an edit saved the stored config_dir again: %+v", p.Purposes)
		}
	}
}
