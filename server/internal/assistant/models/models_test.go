package models

import (
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestLauncherInputCheck(t *testing.T) {
	ok := LauncherInput{Name: "jv_strong", BaseURL: "https://gw.example.com", Model: "m1", Args: []string{"--dangerously-skip-permissions"}}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	for _, auth := range []string{"api_key", "bearer"} {
		ok.Auth = auth
		if err := ok.Check(); err != nil {
			t.Fatalf("auth %s: %v", auth, err)
		}
	}
	for _, bad := range []LauncherInput{
		{Name: "x", BaseURL: "https://gw.example.com", Model: "m", Auth: "basic"},
		{Name: "claude", BaseURL: "https://gw.example.com", Model: "m"},
		{Name: "a b", BaseURL: "https://gw.example.com", Model: "m"},
		{Name: "x", BaseURL: "gw.example.com", Model: "m"},
		{Name: "x", BaseURL: "https://gw.example.com"},
		{Name: "x", BaseURL: "https://gw.example.com", Model: "m", Args: []string{"; rm -rf ~"}},
		{Name: "x", BaseURL: "https://gw.example.com", Model: "m", Kind: "api", SubagentModel: "s"},
		{Name: "x", BaseURL: "https://gw.example.com", Model: "m", Kind: "api", CustomModel: "c"},
		{Name: "x", BaseURL: "https://gw.example.com", Model: "m", CustomModelDescription: "no name"},
	} {
		if bad.Check() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestPresetForPrefersTheAddedFromPresetThenTheGateway(t *testing.T) {
	presets := []LauncherPreset{
		{ID: "gw/api", Kind: "api", BaseURL: "https://gw.example.com"},
		{ID: "gw/team", Kind: "launcher", BaseURL: "https://gw.example.com/"},
		{ID: "gw/relay", Kind: "launcher", BaseURL: "https://relay.example.com"},
	}
	if pr, ok := PresetFor(presets, "gw/relay", "https://gw.example.com"); !ok || pr.ID != "gw/relay" {
		t.Fatal("the preset it was added from wins:", pr.ID, ok)
	}
	if pr, ok := PresetFor(presets, "", "HTTPS://GW.example.com"); !ok || pr.ID != "gw/team" {
		t.Fatal("by gateway, launcher kind only, case and trailing slash ignored:", pr.ID, ok)
	}
	if _, ok := PresetFor(presets, "", "https://other.example.com"); ok {
		t.Fatal("no preset for another gateway")
	}
	if _, ok := PresetFor(presets, "", ""); ok {
		t.Fatal("no gateway matches nothing")
	}
}

func TestWithPresetModelsKeepsTheLaunchersOwnFirst(t *testing.T) {
	res := proto.LauncherModels{Agent: "claude", Models: []proto.AgentModel{
		{ID: "default", Default: true}, {ID: "opus", Resolved: "m-1"}, {ID: "m-2"},
	}}
	pr := LauncherPreset{Name: "Example Gateway", Models: []extension.ProviderModel{
		{ID: "m-1"}, {ID: "m-2"}, {ID: "m-3", Name: "Model Three"}, {ID: ""}, {ID: "m-4"}, {ID: "m-3"},
	}}
	got := withPresetModels(res, pr).Models
	var ids []string
	for _, m := range got {
		ids = append(ids, m.ID)
	}
	if fmt.Sprint(ids) != "[default opus m-2 m-3 m-4]" {
		t.Fatal(ids)
	}
	if got[3].Name != "Model Three" || got[3].Description != "Example Gateway" || got[4].Name != "m-4" {
		t.Fatalf("%+v", got[3:])
	}
}
