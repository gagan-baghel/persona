//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgentStartSpeedResolution11141(t *testing.T) {
	const base = `"machine":"server","cwd":"/home/me/src/app","prompt":"check the build"`
	for _, tc := range []struct {
		name, args, tierSpeed, wantLauncher, wantModel, wantSpeed string
	}{
		{name: "preset", args: `"tier":"standard"`, tierSpeed: "fast", wantLauncher: "codex", wantModel: "gpt-tier", wantSpeed: "fast"},
		{name: "explicit wins over preset", args: `"tier":"standard","speed":"ultrafast"`, tierSpeed: "fast", wantLauncher: "codex", wantModel: "gpt-tier", wantSpeed: "ultrafast"},
		{name: "standard overrides preset without an override", args: `"tier":"standard","speed":"standard"`, tierSpeed: "fast", wantLauncher: "codex", wantModel: "gpt-tier"},
		{name: "another model leaves preset speed behind", args: `"tier":"standard","model":"gpt-own"`, tierSpeed: "fast", wantLauncher: "codex", wantModel: "gpt-own"},
		{name: "another launcher leaves preset speed behind", args: `"tier":"standard","launcher":"claude"`, tierSpeed: "fast", wantLauncher: "claude"},
		{name: "explicit speed follows another launcher", args: `"tier":"standard","launcher":"claude","speed":"fast"`, tierSpeed: "ultrafast", wantLauncher: "claude", wantSpeed: "fast"},
		{name: "omitted preserves launcher default", args: `"launcher":"codex"`, wantLauncher: "codex"},
		{name: "standard preserves launcher default", args: `"launcher":"codex","speed":"standard"`, wantLauncher: "codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newSpeedAgentService11141(t)
			putTierProfiles(t, s, "economy", map[string]models.ModelTier{"standard": speedTier11141(t,
				models.ModelTier{Launcher: "codex", Model: "gpt-tier", Effort: "high"}, tc.tierSpeed)}, nil)
			out := runSpeedTool11141(t, s, f, ToolCall{MachineID: "server", SessionID: "sleep-000-0000", Name: "agent_start",
				Arguments: json.RawMessage(`{` + base + `,` + tc.args + `}`)}, true)
			if out.result.IsError {
				t.Fatalf("agent_start: %+v", out.result)
			}
			if out.card == nil || out.startsBeforeAnswer != 0 {
				t.Fatalf("approval before start: card %+v, starts before answer %d", out.card, out.startsBeforeAnswer)
			}
			starts := startsOf(f)
			if len(starts) != 1 {
				t.Fatalf("starts: %v", starts)
			}
			st := starts[0]
			if st["launcher"] != tc.wantLauncher || unset(st["model"]) && tc.wantModel != "" || st["model"] != tc.wantModel && tc.wantModel != "" {
				t.Fatalf("launcher/model: %v", st)
			}
			if got, _ := st["speed"].(string); got != tc.wantSpeed {
				t.Errorf("session.start speed = %q, want %q: %v", got, tc.wantSpeed, st)
			}
			if tc.wantSpeed != "" && !strings.Contains(out.card.Summary, tc.wantSpeed) {
				t.Errorf("approval card does not disclose %q: %s", tc.wantSpeed, out.card.Summary)
			}
		})
	}
}

func TestAgentStartExplicitTierModelEffortAndSpeed(t *testing.T) {
	for _, tc := range []struct {
		name, model, wantModel, wantEffort, wantSpeed string
	}{
		{name: "explicit different model", model: "gpt-own", wantModel: "gpt-own"},
		{name: "explicit same model", model: "gpt-tier", wantModel: "gpt-tier", wantEffort: "high", wantSpeed: "fast"},
		{name: "explicit alias of the tier model", model: "gpt-tier[1m]", wantModel: "gpt-tier", wantEffort: "high", wantSpeed: "fast"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newSpeedAgentService11141(t)
			f.agentModels = map[string][]proto.AgentModel{"codex": {{ID: "gpt-tier"}, {ID: "gpt-own"}}, "claude": {{ID: "other"}}}
			putTierProfiles(t, s, "economy", map[string]models.ModelTier{"standard": speedTier11141(t,
				models.ModelTier{Launcher: "codex", Model: "gpt-tier", Effort: "high", Candidates: []models.TierCandidate{
					{Launcher: "codex", Model: "gpt-tier", Effort: "high", Speed: "fast"},
					{Launcher: "claude", Model: "other", Effort: "low"},
				}}, "fast")}, nil)
			out := runSpeedTool11141(t, s, f, ToolCall{MachineID: "server", SessionID: "sleep-000-0000", Name: "agent_start",
				Arguments: json.RawMessage(`{"machine":"server","cwd":"/home/me/src/app","prompt":"check the build","tier":"standard","model":"` + tc.model + `"}`)}, true)
			if out.result.IsError {
				t.Fatalf("agent_start: %+v", out.result)
			}
			starts := startsOf(f)
			if len(starts) != 1 {
				t.Fatalf("starts: %v", starts)
			}
			st := starts[0]
			if st["model"] != tc.wantModel {
				t.Fatalf("model = %v, want %q: %v", st["model"], tc.wantModel, st)
			}
			if got, _ := st["effort"].(string); got != tc.wantEffort {
				t.Fatalf("effort = %q, want %q: %v", got, tc.wantEffort, st)
			}
			if got, _ := st["speed"].(string); got != tc.wantSpeed {
				t.Fatalf("speed = %q, want %q: %v", got, tc.wantSpeed, st)
			}
		})
	}
}

func TestAgentStartSingleCandidateTierAliasEffortAndSpeed(t *testing.T) {
	for _, tc := range []struct {
		name, model, wantModel, wantEffort, wantSpeed string
	}{
		{name: "alias keeps effort and speed", model: "gpt-tier[1m]", wantModel: "gpt-tier[1m]", wantEffort: "high", wantSpeed: "fast"},
		{name: "different model clears effort and speed", model: "gpt-own", wantModel: "gpt-own"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newSpeedAgentService11141(t)
			f.agentModels = map[string][]proto.AgentModel{"codex": {{ID: "gpt-tier"}, {ID: "gpt-own"}}}
			putTierProfiles(t, s, "economy", map[string]models.ModelTier{"standard": speedTier11141(t,
				models.ModelTier{Launcher: "codex", Model: "gpt-tier", Effort: "high"}, "fast")}, nil)
			out := runSpeedTool11141(t, s, f, ToolCall{MachineID: "server", SessionID: "sleep-000-0000", Name: "agent_start",
				Arguments: json.RawMessage(`{"machine":"server","cwd":"/home/me/src/app","prompt":"check the build","tier":"standard","model":"` + tc.model + `"}`)}, true)
			if out.result.IsError {
				t.Fatalf("agent_start: %+v", out.result)
			}
			starts := startsOf(f)
			if len(starts) != 1 {
				t.Fatalf("starts: %v", starts)
			}
			st := starts[0]
			if st["model"] != tc.wantModel {
				t.Fatalf("model = %v, want %q: %v", st["model"], tc.wantModel, st)
			}
			if got, _ := st["effort"].(string); got != tc.wantEffort {
				t.Fatalf("effort = %q, want %q: %v", got, tc.wantEffort, st)
			}
			if got, _ := st["speed"].(string); got != tc.wantSpeed {
				t.Fatalf("speed = %q, want %q: %v", got, tc.wantSpeed, st)
			}
		})
	}
}

func TestAgentStartSpeedRefusedBeforeApproval11141(t *testing.T) {
	for _, tc := range []struct{ name, launcher, speed string }{
		{name: "unsupported agent", launcher: "agy", speed: "fast"},
		{name: "Claude ultrafast", launcher: "claude", speed: "ultrafast"},
		{name: "invalid speed", launcher: "codex", speed: "ludicrous"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newSpeedAgentService11141(t)
			args, err := json.Marshal(map[string]any{"machine": "server", "cwd": "/home/me/src/app", "prompt": "check the build",
				"launcher": tc.launcher, "speed": tc.speed})
			if err != nil {
				t.Fatal(err)
			}
			out := runSpeedTool11141(t, s, f, ToolCall{MachineID: "server", SessionID: "sleep-000-0000", Name: "agent_start", Arguments: args}, false)
			if !out.result.IsError || out.card != nil {
				t.Fatalf("faster speed was not refused before approval: result %+v card %+v", out.result, out.card)
			}
			if len(startsOf(f)) != 0 || len(s.pendingQuestions()) != 0 {
				t.Fatalf("refusal started or asked: starts %v cards %v", startsOf(f), s.pendingQuestions())
			}
		})
	}
}

func TestAgentResumeSpeedRefused11141(t *testing.T) {
	for _, method := range []string{"agents.start_params", "agents.resume_params"} {
		t.Run(method, func(t *testing.T) {
			f := newFakeHub()
			f.launcherList = []proto.Launcher{{Name: "codex", Agent: "codex"}}
			s := newTestService(t, f)
			setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.codex"})
			var err error
			switch method {
			case "agents.start_params":
				_, err = s.AgentStartParams(context.Background(), AgentStartParams{MachineID: "box",
					Params: map[string]any{"resume_session_id": "old-session", "speed": "fast"}})
			case "agents.resume_params":
				_, err = s.AgentResumeParams(context.Background(), AgentResumeParams{MachineID: "box", SessionID: "old-session",
					Params: map[string]any{"text": "continue", "speed": "fast"}})
			}
			if err == nil {
				t.Fatal("a resume accepted faster speed")
			}
			if len(startsOf(f)) != 0 || len(s.pendingQuestions()) != 0 {
				t.Fatalf("resume refusal started or asked: starts %v cards %v", startsOf(f), s.pendingQuestions())
			}
		})
	}
}
