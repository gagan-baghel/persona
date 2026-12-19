package models

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAssistantLauncherModelsAreScopedAndCachedSeparately(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	f.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
		var p struct{ Purpose string }
		_ = json.Unmarshal(raw, &p)
		model := "provider-model"
		if p.Purpose == "assistant" {
			model = "shell-model"
		}
		return proto.LauncherModels{Agent: "claude", Models: []proto.AgentModel{{ID: model}}}, nil
	})
	for _, purpose := range []string{"", "assistant", ""} {
		want := "provider-model"
		if purpose == "assistant" {
			want = "shell-model"
		}
		r := request(s, "GET", "/api/v1/machines/server/launchers/claude/models?purpose="+purpose, "")
		if r.Code != 200 || !strings.Contains(r.Body.String(), want) {
			t.Fatalf("%s: %d %s", purpose, r.Code, r.Body.String())
		}
		ctx := WithLauncherPurpose(context.Background(), purpose)
		set := s.LauncherModelSet(ctx, "server", "claude")
		if !set[want] || len(set) != 1 {
			t.Fatalf("%s cached models: %v", purpose, set)
		}
	}
}

func TestAgentLauncherModelsPassExplicitHost(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	f.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
		var params map[string]any
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		model := "default-model"
		switch params["host"] {
		case proto.EngineHerdr:
			model = "pane-model"
		case "agy":
			model = "companion-model"
		}
		if params["purpose"] == "assistant" && params["host"] != nil {
			t.Error("assistant catalog has an engine host")
		}
		return proto.LauncherModels{Agent: "agy", Models: []proto.AgentModel{{ID: model}}}, nil
	})
	for _, tc := range []struct{ query, want string }{
		{"", "default-model"},
		{"?host=herdr", "pane-model"},
		{"?host=agy", "companion-model"},
		{"", "default-model"},
		{"?purpose=assistant&host=herdr", "default-model"},
		{"?purpose=assistant&host=agy", "default-model"},
	} {
		r := request(s, "GET", "/api/v1/machines/server/launchers/agy/models"+tc.query, "")
		if r.Code != 200 || !strings.Contains(r.Body.String(), tc.want) {
			t.Fatalf("%q: %d %s, want %s", tc.query, r.Code, r.Body.String(), tc.want)
		}
	}
}

func TestAssistantLauncherCheckPassesPurposeToNode(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	f.answerNode(assistantwire.DeviceLaunchersCheck, func(_ string, raw json.RawMessage) (any, error) {
		var p struct{ Purpose string }
		_ = json.Unmarshal(raw, &p)
		return proto.LauncherCheck{OK: true, Answer: "checked:" + p.Purpose}, nil
	})
	for _, purpose := range []string{"assistant", ""} {
		r := request(s, "POST", "/api/v1/launchers/claude/check?machine=server&purpose="+purpose, "")
		if r.Code != 200 || !strings.Contains(r.Body.String(), `"answer":"checked:`+purpose+`"`) {
			t.Fatalf("%s: %d %s", purpose, r.Code, r.Body.String())
		}
	}
}

func TestAssistantLauncherResolutionUsesScopedCatalog(t *testing.T) {
	for _, primeAgent := range []bool{false, true} {
		name := "without_agent_cache"
		if primeAgent {
			name = "with_agent_cache"
		}
		t.Run(name, func(t *testing.T) {
			f := newFakeHub().withMachine()
			s := newTestService(t, f)
			f.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
				var p struct{ Purpose string }
				_ = json.Unmarshal(raw, &p)
				model := "engine-model"
				if p.Purpose == "assistant" {
					model = "shell-model"
				}
				return proto.LauncherModels{Agent: "claude", Models: []proto.AgentModel{{ID: "default", Resolved: model, Default: true}}}, nil
			})
			if primeAgent {
				s.LauncherModelSet(context.Background(), "server", "shared")
			}
			aliases, model := s.LauncherModelResolution(WithLauncherPurpose(context.Background(), "assistant"), "server", "shared")
			if model != "shell-model" || aliases["default"] != "shell-model" {
				t.Fatalf("assistant resolution reused another purpose: aliases=%v default=%q", aliases, model)
			}
		})
	}
}
