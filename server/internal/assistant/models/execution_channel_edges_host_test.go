package models

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAskLauncherModelsFiltersAndMarksChannelEdges(t *testing.T) {
	s, f, store := modelService(t)
	ctx := context.Background()
	ch := syntheticMultiProtocolChannel()
	for i := range ch.Models {
		ch.Models[i].OwnedBy = "example-owner"
	}
	if err := store.PutSetting(ctx, ExecChannelsKey, []StoredChannel{ch}); err != nil {
		t.Fatalf("seed channel catalog: %v", err)
	}

	// Simulate a node whose Codex CLI returns cross-protocol models from the gateway's /v1/models
	// and whose Claude CLI returns its default + native rows before the hub appends channel models.
	f.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
		var req struct{ Name string }
		_ = json.Unmarshal(raw, &req)
		switch req.Name {
		case "relaygate":
			return proto.LauncherModels{
				Agent: "claude",
				Models: []proto.AgentModel{
					{ID: "default", Name: "Default (recommended)", Resolved: "claude-opus-5-5", Default: true},
					{ID: "claude-opus-5-5", Name: "Opus 5.5"},
					{ID: "gpt-6.2-sol", Name: "GPT-6.2 Sol"},
					{ID: "gemini-4-argon", Name: "Gemini 4 Argon"},
				},
			}, nil
		case "relaygate-codex":
			return proto.LauncherModels{
				Agent: "codex",
				Models: []proto.AgentModel{
					{ID: "gpt-6.2-sol", Name: "GPT-6.2 Sol", Default: true},
					{ID: "claude-opus-5-5", Name: "claude-opus-5-5", Description: "Served through the RelayGate gateway."},
					{ID: "claude-sonnet-5-5", Name: "claude-sonnet-5-5", Description: "Served through the RelayGate gateway."},
					{ID: "gemini-4-neon", Name: "gemini-4-neon", Description: "Served through the RelayGate gateway."},
					{ID: "gemini-4-argon", Name: "gemini-4-argon", Description: "Served through the RelayGate gateway."},
				},
			}, nil
		default:
			t.Fatalf("unexpected launcher %q", req.Name)
			return nil, nil
		}
	})

	claudeRes, err := s.AskLauncherModels(ctx, "server", "relaygate", false)
	if err != nil {
		t.Fatalf("askLauncherModels(relaygate): %v", err)
	}
	claudeByID := map[string]proto.AgentModel{}
	for _, m := range claudeRes.Models {
		claudeByID[m.ID] = m
	}
	if claudeByID["claude-opus-5-5"].OwnedBy != "example-owner" || claudeByID["gemini-4-neon"].OwnedBy != "example-owner" || claudeByID["default"].OwnedBy != "example-owner" {
		t.Fatalf("unexpected channel owners: %+v", claudeByID)
	}
	if _, ok := claudeByID["gpt-6.2-sol"]; ok {
		t.Errorf("claude alias leaked incompatible GPT model: %+v", claudeRes.Models)
	}
	if _, ok := claudeByID["gemini-4-argon"]; ok {
		t.Errorf("claude alias leaked incompatible Gemini model: %+v", claudeRes.Models)
	}
	if got := claudeByID["claude-opus-5-5"].EdgeTier; got != "" {
		t.Errorf("native claude-opus-5-5 EdgeTier = %q, want empty", got)
	}
	if got := claudeByID["gemini-4-neon"].EdgeTier; got != proto.EdgeBridgedStable {
		t.Errorf("bridged gemini-4-neon EdgeTier = %q, want %q", got, proto.EdgeBridgedStable)
	}
	if _, ok := claudeByID["default"]; !ok {
		t.Errorf("default entry should be preserved")
	}

	codexRes, err := s.AskLauncherModels(ctx, "server", "relaygate-codex", false)
	if err != nil {
		t.Fatalf("askLauncherModels(relaygate-codex): %v", err)
	}
	codexByID := map[string]proto.AgentModel{}
	for _, m := range codexRes.Models {
		codexByID[m.ID] = m
	}
	for _, forbidden := range []string{"claude-opus-5-5", "gemini-4-neon", "gemini-4-argon"} {
		if _, ok := codexByID[forbidden]; ok {
			t.Errorf("codex alias leaked incompatible model %q: %+v", forbidden, codexRes.Models)
		}
	}
	if got := codexByID["gpt-6.2-sol"].EdgeTier; got != "" {
		t.Errorf("native gpt-6.2-sol EdgeTier = %q, want empty", got)
	}
	if got := codexByID["claude-sonnet-5-5"].EdgeTier; got != proto.EdgeBridgedExperimental {
		t.Errorf("bridged claude-sonnet-5-5 EdgeTier = %q, want %q", got, proto.EdgeBridgedExperimental)
	}
}

func TestApplyChannelModelEdgesUpgradesLegacyBindingsChannel(t *testing.T) {
	s, _, store := modelService(t)
	ctx := context.Background()
	legacy := StoredChannel{
		Name:        "legacy-relay",
		DisplayName: "Legacy Relay",
		BaseURL:     "https://legacy-relay.example.invalid",
		LegacyBindings: []proto.LegacyChannelBinding{
			{Runtime: "claude", Alias: "legacy-relay"},
		},
		Models: []proto.ChannelModel{
			{Canonical: "claude-opus-5-5", Name: "Claude Opus 5.5", Family: "claude"},
		},
	}
	if err := store.PutSetting(ctx, ExecChannelsKey, []StoredChannel{legacy}); err != nil {
		t.Fatalf("seed legacy channel catalog: %v", err)
	}
	res := s.ApplyChannelModelEdges(ctx, "legacy-relay", proto.LauncherModels{
		Agent: "claude",
		Models: []proto.AgentModel{
			{ID: "default", Name: "Default (recommended)", Resolved: "claude-opus-5-5", Default: true},
			{ID: "claude-opus-5-5", Name: "Opus 5.5"},
		},
	})
	found := false
	for _, m := range res.Models {
		if m.ID == "claude-opus-5-5" {
			found = true
			if m.EdgeTier != "" {
				t.Errorf("legacy native claude-opus-5-5 EdgeTier = %q, want empty", m.EdgeTier)
			}
		}
	}
	if !found {
		t.Fatalf("legacy bindings-only channel dropped listed model: %+v", res.Models)
	}
}
