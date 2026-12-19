//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestExplicitLauncherBypassesTierCatalogInAgentStarts(t *testing.T) {
	newService := func(t *testing.T) (*Service, *fakeHub) {
		t.Helper()
		s, f := pickerService(t, map[string]models.ModelTier{
			"dev": {Launcher: "fast", Model: "gone-0", Candidates: []models.TierCandidate{
				{Launcher: "fast", Model: "gone-0"}, {Launcher: "claude", Model: "gone-1"},
			}},
		})
		f.launcherList = []proto.Launcher{{Name: "fast"}, {Name: "claude"}, {Name: "own"}}
		f.agentModels = map[string][]proto.AgentModel{
			"fast": {{ID: "catalog-only"}}, "claude": {{ID: "catalog-other"}}, "own": {{ID: "own-model"}},
		}
		return s, f
	}

	t.Run("agent_start", func(t *testing.T) {
		s, f := newService(t)
		args := json.RawMessage(`{"machine":"server","cwd":"/code/app","prompt":"Inspect","tier":"dev","launcher":"own"}`)
		if _, err := s.runTool(context.Background(), "server", "conv1", "agent_start", args); err != nil {
			t.Fatalf("an explicit launcher was held to the tier's model catalog: %v", err)
		}
		starts := f.started()
		if len(starts) != 1 || starts[0]["launcher"] != "own" || starts[0]["model"] != nil {
			t.Fatalf("explicit-launcher start = %+v", starts)
		}
	})

	t.Run("a2a_send_resolve", func(t *testing.T) {
		s, _ := newService(t)
		r, pick, err := s.testResolve(context.Background(), assistantwire.LaunchDraftInput{Machine: "server", Preset: "dev", Launcher: "own"}, false)
		if err != nil {
			t.Fatalf("an explicit launcher was held to the tier's model catalog: %v", err)
		}
		if pick != nil || r.LegacyLauncher != "own" {
			t.Fatalf("a launcher of the caller's own took from the tier: %+v %+v", r, pick)
		}
	})
}
