package models

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

// A bare family name ("gemini", "gpt", "claude") is never a model ID: whichever start path carries it (agent_start,
// task_plan's task start, a tier or one of its candidates, a2a_send's tier, an owner hand-off), the node is sent the
// launcher's model of that family, or no model at all for the launcher's own default, never the bare name, and it is
// refused before anything runs where neither holds. These are the regressions behind "Unknown model ID: gemini".

// familyModelFixture is the root's familyModelFixture (launcher_model_family_test, kept there for the root's own
// tests) on its newSpeedAgentService11141 (testkit_fleet) and healthHub (testkit_schedule, on claudeMDHub): machine
// server, the hub's own, with the main conversation and three more of the assistant's, listing codex, claude and agy,
// whose model lists are agy's agyModels and codex's one default, with the root's answers (withRootHostL2).
func familyModelFixture(t *testing.T, agyModels []proto.AgentModel) (*Component, *serviceHost) {
	t.Helper()
	f := newFakeHub()
	f.devices = []assistantwire.Device{{ID: "server", Name: "服务器", Kind: "local", Home: "/home/me"}}
	f.hello.Assistant.Machines = []string{"server"}
	f.hello.Assistant.MachineID = "server"
	sessions := []proto.Session{
		{SessionID: "main-0000-0000", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "Persona", LastText: "今天的会"},
		{SessionID: "work-0000-0000", Cwd: "/home/me/.persona/assistant", Assistant: true, Title: "1105 | 研究 | 工作的事", LastText: "工作"},
		{SessionID: "sleep-000-0000", Cwd: "/home/me/.persona/health", Assistant: true, Space: identity.SpaceHealth, Title: "睡眠", LastText: "睡了 6 小时"},
		{SessionID: "steps-000-0000", Cwd: "/home/me/.persona/health", Assistant: true, Title: "步数", LastText: "8000 步"}, // Space from its directory
	}
	f.sessions["server"] = sessions
	f.launcherList = []proto.Launcher{{Name: "codex", Agent: "codex"}, {Name: "claude", Agent: "claude"}, {Name: "agy", Agent: "agy"}}
	withRootHostL2(f)
	s := newTestService(t, f)
	f.setSessions("server", sessions...) // the root's hub answers the component's session reads from the same lists
	setSettings(t, s, func(v *rootSettings) { v.MachineID, v.Main = "server", "main-0000-0000" })
	f.agentModels = map[string][]proto.AgentModel{"agy": agyModels, "codex": {{ID: "gpt-test-main", Default: true}}}
	return s, f
}

var agyFamilyList = []proto.AgentModel{{ID: "claude-test-x"}, {ID: "gemini-test-pro"}, {ID: "gemini-test-neon-xhigh", Default: true}}

// chooseTierCandidate and keepTierCandidate read a candidate's bare family name as the launcher's model of it: a list
// that has one offers it, a list that says what it runs without one rejects the candidate, an unreadable list leaves
// it to the start's fit.
func TestResolveCandidateModelFamilies(t *testing.T) {
	s, f := familyModelFixture(t, agyFamilyList)
	f.agentModels["claude-only"] = []proto.AgentModel{{ID: "claude-test-x", Default: true}}
	ctx := context.Background()
	for _, tc := range []struct {
		launcher, model, want string
		offered               bool
	}{
		{launcher: "agy", model: "gemini", want: "gemini-test-neon-xhigh", offered: true},
		{launcher: "agy", model: "claude", want: "claude-test-x", offered: true},
		{launcher: "agy", model: "gpt", offered: false},
		{launcher: "codex", model: "gpt", want: "gpt-test-main", offered: true},
		{launcher: "claude-only", model: "gemini", offered: false},
		{launcher: "unread", model: "gemini", want: "gemini", offered: true},
		{launcher: "agy", model: "gemini-test-pro", want: "gemini-test-pro", offered: true},
	} {
		got, offered := s.ResolveCandidateModel(ctx, "server", tc.launcher, tc.model)
		if offered != tc.offered || offered && got != tc.want {
			t.Errorf("resolveCandidateModel(%s, %s) = %q, %v; want %q, %v", tc.launcher, tc.model, got, offered, tc.want, tc.offered)
		}
	}
}

// A launcher a channel keeps for agy (an alias folded into a unified channel) declares the channel's models on the
// manager: with the node's list unreadable, a bare family name still becomes the alias's default model, else the
// first of the family the channel lists (effort-suffixed wire ids included), never the bare name.
func TestFitStartModelOnAChannelAlias(t *testing.T) {
	s, f := familyModelFixture(t, nil)
	ch := StoredChannel{Name: "chan", BaseURL: "https://gateway.example", Models: []proto.ChannelModel{
		{Canonical: "claude-test-x"},
		{Canonical: "gemini-test-neon", Efforts: []string{"low", "xhigh"}, EffortWire: &proto.EffortWire{Via: proto.EffortModelSuffix}},
	}}
	plain := ch.Alias(ChannelRun{ChannelAliasName: ChannelAliasName{Runtime: "agy", Name: "agy-chan"}, BaseURL: ch.BaseURL})
	pinned := ch.Alias(ChannelRun{ChannelAliasName: ChannelAliasName{Runtime: "agy", Name: "agy-chan-pinned", Model: "gemini-test-neon-xhigh"}, BaseURL: ch.BaseURL})
	putLaunchers(t, s, plain, pinned)
	f.agentModels["agy-chan"], f.agentModels["agy-chan-pinned"] = nil, nil
	ctx := context.Background()
	m := assistantwire.Device{ID: "server", Name: "server"}
	for _, tc := range []struct{ launcher, model, want string }{
		{launcher: "agy-chan", model: "gemini", want: "gemini-test-neon"},
		{launcher: "agy-chan-pinned", model: "gemini", want: "gemini-test-neon"},
		{launcher: "agy-chan", model: "claude", want: "claude-test-x"},
	} {
		r, _, err := testResolveL2(s, ctx, assistantwire.LaunchDraftInput{Machine: m.ID, Launcher: tc.launcher, Model: tc.model}, false)
		params := map[string]any{}
		if err == nil {
			s.ApplyResolvedToParams(ctx, r, params)
		}
		if err != nil || r.Model != tc.want || params["explicit_model"] != r.WireModel {
			t.Errorf("%s %s: resolved = %+v, params = %v, err = %v; want %q", tc.launcher, tc.model, r, params, err, tc.want)
		}
	}
	if _, _, err := testResolveL2(s, ctx, assistantwire.LaunchDraftInput{Machine: m.ID, Launcher: "agy-chan", Model: "gpt"}, false); err == nil {
		t.Fatal("gpt on a channel that lists no GPT model should fail")
	}
}

// a2a_send's new Agent on a tier: the stored run carries the concrete model, so the start that goes out later does.
func TestAgentStartTierFitsAFamilyNameForA2A(t *testing.T) {
	s, _ := familyModelFixture(t, agyFamilyList)
	putTierProfilesL3(t, s, "economy", map[string]ModelTier{"dev": {Launcher: "agy", Model: "gemini"}}, nil)
	m, ok := s.host.Device(context.Background(), "server")
	if !ok {
		t.Fatal("no server device")
	}
	resolved, _, err := s.ResolveLaunch(context.Background(), LaunchResolveReq{
		Draft:   assistantwire.LaunchDraftInput{Machine: m.ID, Preset: "dev"},
		DraftFn: launchadapt.DraftFromA2ASend,
		Caller:  assistantwire.LaunchCallerInput{Ceiling: "full", Outbound: "allowed", PromptReadonly: true},
	})
	if err != nil || resolved.Runtime != "agy" || resolved.Model != "gemini-test-neon-xhigh" {
		t.Fatalf("resolveLaunch = %+v, %v; want agy with gemini-test-neon-xhigh", resolved, err)
	}
	request := map[string]any{}
	s.ApplyResolvedToParams(context.Background(), resolved, request)
	if request["model"] != "gemini-test-neon-xhigh" || request["explicit_model"] != "gemini-test-neon-xhigh" {
		t.Fatalf("applied request = %v", request)
	}
}

func TestFitFamilyModelLeavesOtherAgentsAlone(t *testing.T) {
	s, _ := familyModelFixture(t, nil)
	ctx := context.Background()
	m := assistantwire.Device{ID: "server", Name: "server"}
	for _, tc := range []struct{ agent, model string }{{"agy", "gpt"}, {"codex", "claude"}, {"claude", "gemini"}} {
		if _, _, err := testResolveL2(s, ctx, assistantwire.LaunchDraftInput{Machine: m.ID, Launcher: tc.agent, Model: tc.model}, false); err == nil {
			t.Errorf("%s %s with no list: expected model refusal", tc.agent, tc.model)
		}
	}
}

func TestTierPickAndKeepHonorAGYQuotaAfterModelResolution(t *testing.T) {
	agyCatalog := []proto.AgentModel{
		{ID: "claude-test-x"},
		{ID: "gemini-test-pro"},
		{ID: "gemini-test-neon-xhigh", Default: true, Aliases: []string{"neon-xhigh"}},
	}
	s, _ := familyModelFixture(t, agyCatalog)
	ctx := context.Background()
	reset := time.Now().Add(time.Hour)
	s.RecordHealth(ctx, "server", "agy", HealthResult{
		Agent:    "agy",
		Model:    "gemini-test-neon-xhigh",
		Kind:     ErrKindUsageLimit,
		Err:      "Individual quota reached. Resets in 1h.",
		ResetsAt: &reset,
		Source:   HealthSourceSession,
	})

	// Launcher-only availability check (no model arg) keeps AGY selectable for healthy models (#19402).
	if ok, reason, _ := s.AvailabilityOn("server").Check(ctx, "agy"); !ok {
		t.Fatalf("launcher-only Check(agy) = false (%q), want true", reason)
	}

	for _, tc := range []struct {
		name         string
		agyModel     string
		keep         *TierKeep
		wantLauncher string
		wantModel    string
	}{
		{
			name:         "bare family gemini resolves to exhausted default and fails over to codex",
			agyModel:     "gemini",
			wantLauncher: "codex",
			wantModel:    "gpt-test-main",
		},
		{
			name:         "empty model uses exhausted agy default and fails over to codex",
			agyModel:     "",
			wantLauncher: "codex",
			wantModel:    "gpt-test-main",
		},
		{
			name:         "catalog alias resolves to exhausted model and fails over to codex",
			agyModel:     "neon-xhigh",
			wantLauncher: "codex",
			wantModel:    "gpt-test-main",
		},
		{
			name:     "continuation keep rejects exhausted bare-family candidate and fails over to codex",
			agyModel: "gemini",
			keep: &TierKeep{
				Prev: TaskDispatch{Tier: "dev", Candidate: 0, Launcher: "agy", Model: "gemini"},
			},
			wantLauncher: "codex",
			wantModel:    "gpt-test-main",
		},
		{
			name:         "healthy bare family claude on agy remains selected",
			agyModel:     "claude",
			wantLauncher: "agy",
			wantModel:    "claude-test-x",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tier := ModelTier{
				Launcher: "agy",
				Model:    tc.agyModel,
				Candidates: []TierCandidate{
					{Launcher: "agy", Model: tc.agyModel},
					{Launcher: "codex", Model: "gpt"},
				},
			}
			putTierProfilesL3(t, s, "economy", map[string]ModelTier{"dev": tier}, nil)
			pick, err := s.PickTierCandidate(ctx, "dev", TierFacts{Machine: "server", Keep: tc.keep})
			if err != nil {
				t.Fatalf("PickTierCandidate: %v", err)
			}
			if pick.Tier.Launcher != tc.wantLauncher || pick.Tier.Model != tc.wantModel {
				t.Fatalf("picked (%s, %s), want (%s, %s); checks=%+v",
					pick.Tier.Launcher, pick.Tier.Model, tc.wantLauncher, tc.wantModel, pick.Checks)
			}
		})
	}
}
