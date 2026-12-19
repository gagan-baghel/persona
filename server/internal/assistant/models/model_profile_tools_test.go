package models

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestStartTierOverrideAndUnknown(t *testing.T) {
	s, _, st := modelServiceM8(t)
	ctx := context.Background()
	ps := ModelProfiles{Revision: 1, Profiles: []ModelProfile{{ID: "economy", Name: "Economy", Tiers: map[string]ModelTier{"standard": {Launcher: "codex", Model: "test-standard", Effort: "high"}}}}}
	if err := st.PutSetting(ctx, ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: "economy"}); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name                    string
		in                      assistantwire.LaunchDraftInput
		launcher, model, effort string
	}{
		{"default", assistantwire.LaunchDraftInput{Machine: "box", Preset: "standard"}, "codex", "test-standard", "high"},
		{"other launcher", assistantwire.LaunchDraftInput{Machine: "box", Preset: "standard", Launcher: "other"}, "other", "", ""},
		{"other model", assistantwire.LaunchDraftInput{Machine: "box", Preset: "standard", Model: "test-custom"}, "codex", "test-custom", ""},
		{"explicit effort", assistantwire.LaunchDraftInput{Machine: "box", Preset: "standard", Effort: "low"}, "codex", "test-standard", "low"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, _, err := testResolveL2(s, ctx, tt.in, true)
			if err != nil {
				t.Fatal(err)
			}
			params := map[string]any{}
			s.ApplyResolvedToParams(ctx, r, params)
			for key, want := range map[string]string{"launcher": tt.launcher, "model": tt.model, "effort": tt.effort} {
				got, _ := params[key].(string)
				if got != want {
					t.Fatalf("%s=%q want %q", key, got, want)
				}
			}
			if _, ok := params["tier"]; ok {
				t.Fatal("tier leaked to node")
			}
		})
	}
	if _, _, err := testResolveL2(s, ctx, assistantwire.LaunchDraftInput{Machine: "box", Preset: "missing"}, false); err == nil {
		t.Fatal("unknown tier accepted")
	}
}

// A tier's concrete model is explicit for the start, so a managed gateway node does not swap a Claude ID the tier
// names for its non-Claude dispatch fallback (deepseek-chat).
func TestStartTierModelIsExplicit(t *testing.T) {
	s, _, st := modelServiceM8(t)
	ctx := context.Background()
	ps := ModelProfiles{Revision: 1, Profiles: []ModelProfile{{ID: "economy", Name: "Economy", Tiers: map[string]ModelTier{
		"dev":    {Launcher: "claude", Model: "claude-opus-5-5"},
		"plain":  {Launcher: "claude"},
		"native": {Launcher: "codex", Model: "test-standard"},
	}}}}
	if err := st.PutSetting(ctx, ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: "economy"}); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		in       assistantwire.LaunchDraftInput
		explicit string
	}{
		{"tier model", assistantwire.LaunchDraftInput{Machine: "box", Preset: "dev"}, "claude-opus-5-5"},
		{"other tier model", assistantwire.LaunchDraftInput{Machine: "box", Preset: "native"}, "test-standard"},
		{"tier without model", assistantwire.LaunchDraftInput{Machine: "box", Preset: "plain"}, ""},
		{"caller model kept", assistantwire.LaunchDraftInput{Machine: "box", Preset: "dev", Model: "claude-haiku-5-5"}, "claude-haiku-5-5"},
		{"other launcher", assistantwire.LaunchDraftInput{Machine: "box", Preset: "dev", Launcher: "other"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, _, err := testResolveL2(s, ctx, tt.in, true)
			if err != nil {
				t.Fatal(err)
			}
			params := map[string]any{}
			s.ApplyResolvedToParams(ctx, r, params)
			got, _ := params["explicit_model"].(string)
			if got != tt.explicit {
				t.Fatalf("explicit_model=%q want %q (params %v)", got, tt.explicit, params)
			}
			if model, _ := params["model"].(string); tt.explicit != "" && model != tt.explicit {
				t.Fatalf("model=%q, explicit_model=%q: node would drop the tier's Claude ID", model, tt.explicit)
			}
		})
	}
}
