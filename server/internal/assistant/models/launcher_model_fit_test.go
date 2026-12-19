package models

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestFitStartModelMapsFamiliesAndRefusesMismatches(t *testing.T) {
	s, f := mainChatFixture(t)
	withRootHostL2(f) // a start waits for its machine's list as long as the root's does
	ctx := context.Background()
	f.launcherList = []proto.Launcher{
		{Name: "agy-rt", Agent: "agy", Source: "zshrc"},
		{Name: "gw", Agent: "claude", Source: "zshrc"},
		{Name: "claude", Agent: "claude", Source: "path"},
		{Name: "cx", Agent: "codex", Source: "zshrc"},
	}
	f.agentModels = map[string][]proto.AgentModel{
		"agy-rt": {{ID: "gemini-9-pro"}, {ID: "gemini-9-flash", Default: true}, {ID: "claude-model-x"}},
		"gw":     {{ID: "claude-model-x", Default: true}, {ID: "claude-model-y"}},
		"claude": {{ID: "default", Default: true}, {ID: "claude-model-x"}},
	}
	for _, tc := range []struct {
		name, launcher, model, want string
		refused                     bool
	}{
		{"gemini on agy", "agy-rt", "gemini", "gemini-9-flash", false},
		{"case-insensitive family", "agy-rt", " Gemini ", "gemini-9-flash", false},
		{"claude on agy", "agy-rt", "claude", "claude-model-x", false},
		{"listed model stays", "agy-rt", "gemini-9-pro", "gemini-9-pro", false},
		{"gpt on agy refused", "agy-rt", "gpt", "", true},
		{"gpt-9 on agy refused", "agy-rt", "gpt-9", "", true},
		{"gemini on claude-only refused", "gw", "gemini", "", true},
		{"gemini-9-pro on claude-only refused", "gw", "gemini-9-pro", "", true},
		{"unknown-list own family", "cx", "gpt", "", false},
		{"unknown-list other family refused", "cx", "gemini", "", true},
		{"unknown-list model ID", "cx", "gemini-9-pro", "gemini-9-pro", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _, err := testResolveL2(s, ctx, assistantwire.LaunchDraftInput{Machine: "server", Launcher: tc.launcher, Model: tc.model}, true)
			if tc.refused {
				if err == nil {
					t.Fatalf("expected refusal, got %+v", r)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			params := map[string]any{}
			s.ApplyResolvedToParams(ctx, r, params)
			if tc.want != "" && (params["model"] != tc.want || params["explicit_model"] != tc.want) {
				t.Fatalf("params = %v; want model %q", params, tc.want)
			}
		})
	}
}
