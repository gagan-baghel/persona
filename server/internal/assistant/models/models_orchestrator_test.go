package models

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestOrchestratorResolutionEditProfilesAndApply(t *testing.T) {
	s, f, st := modelService(t)
	ctx := context.Background()
	f.hello.Models.Launchers = map[string][]assistantwire.ConfiguredLauncher{
		"server": {{Launcher: proto.Launcher{Name: "agy", Agent: "agy"}, AgentType: "agy"}},
	}
	f.zshrc = map[string][]proto.Launcher{
		"server": {{Name: "agy", Agent: "agy", Source: "zshrc"}},
	}
	putLaunchers(t, s, StoredLauncher{
		ManagedLauncher: proto.ManagedLauncher{Name: "claude-gw", Kind: "launcher", BaseURL: "https://example.invalid"},
	})

	agyModels := []proto.AgentModel{
		{ID: "gemini-4-neon-high", Name: "Gemini 4 Neon (High)"},
		{ID: "gemini-4-neon-xhigh", Name: "Gemini 4 Neon (XHigh)"},
		{ID: "gemini-4-argon-xhigh", Name: "Gemini 4 Argon (XHigh)"},
		{ID: "gemini-4-hydrogen-medium", Name: "Gemini 4 Hydrogen (Medium)"},
		{ID: "gemini-4-hydrogen-high", Name: "Gemini 4 Hydrogen (High)"},
		{
			ID:   "gemini-pro-orchestrator-neon",
			Name: "Orchestrator (Neon)",
			Orchestrator: &proto.OrchestratorSpec{
				DefaultPlanner:  "gemini-4-neon-high",
				DefaultExecutor: "gemini-4-hydrogen-high",
			},
		},
	}

	f.answerNode(assistantwire.DeviceLaunchersModelCheck, func(_ string, raw json.RawMessage) (any, error) {
		var args struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(raw, &args)
		if args.Name == "agy" {
			return map[string]string{"agent": "agy"}, nil
		}
		return map[string]string{"agent": "claude"}, nil
	})
	f.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, _ json.RawMessage) (any, error) {
		return proto.LauncherModels{
			Agent:  "agy",
			Models: agyModels,
			LocalDefault: &proto.LocalCLIDefault{
				Model:          "gemini-pro-orchestrator-neon",
				ModelName:      "Orchestrator (Neon)",
				Orchestrator:   &proto.OrchestratorConfig{Planner: "gemini-4-neon-xhigh", Executor: "gemini-4-hydrogen-medium"},
				OriginFile:     "~/.gemini/antigravity-cli/settings.json",
				SettingsTarget: "agy",
			},
		}, nil
	})

	if err := st.PutSetting(ctx, ModelRecordKey("agent.new"), ModelRecord{
		Revision: 0,
		Binding:  assistantwire.ModelBinding{Provider: "launcher.agy", Model: "gemini-pro-orchestrator-neon"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, ModelRecordKey("agent.delegate"), ModelRecord{
		Revision: 0,
		Binding: assistantwire.ModelBinding{
			Provider:     "launcher.agy",
			Model:        "gemini-pro-orchestrator-neon",
			Orchestrator: proto.OrchestratorConfig{Planner: "gemini-4-argon-xhigh"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Warm launcher models + local default cache, as clients do when opening model pickers/settings.
	if rm := request(s, http.MethodGet, "/api/v1/model-config/providers/launcher.agy/models", ""); rm.Code != http.StatusOK {
		t.Fatalf("GET /model-config/providers/launcher.agy/models = %d %s", rm.Code, rm.Body.String())
	}

	// GET /model-config populates LocalCLIDefault fallback and clears effort on Orchestrator models.
	r := request(s, http.MethodGet, "/api/v1/model-config", "")
	if r.Code != http.StatusOK {
		t.Fatalf("GET /model-config = %d %s", r.Code, r.Body.String())
	}
	agentNew := purposeOf(t, s, "agent.new")
	if agentNew.EffectiveResolved == nil || agentNew.EffectiveResolved.Orchestrator == nil ||
		agentNew.EffectiveResolved.Orchestrator.Planner != "gemini-4-neon-xhigh" ||
		agentNew.EffectiveResolved.Orchestrator.Executor != "gemini-4-hydrogen-medium" ||
		agentNew.EffectiveResolved.Effort != "" {
		t.Fatalf("unexpected agent.new resolved: %+v", agentNew.EffectiveResolved)
	}

	// Partial role override merges planner override with local CLI executor fallback.
	delegate := purposeOf(t, s, "agent.delegate")
	if delegate.EffectiveResolved == nil || delegate.EffectiveResolved.Orchestrator == nil ||
		delegate.EffectiveResolved.Orchestrator.Planner != "gemini-4-argon-xhigh" ||
		delegate.EffectiveResolved.Orchestrator.Executor != "gemini-4-hydrogen-medium" {
		t.Fatalf("unexpected delegate resolved: %+v", delegate.EffectiveResolved)
	}

	// Putting recursive Orchestrator role fails closed.
	badRec := request(s, http.MethodPut, "/api/v1/model-config/purposes/agent.new",
		`{"revision":0,"provider":"launcher.agy","model":"gemini-pro-orchestrator-neon","orchestrator":{"planner":"gemini-pro-orchestrator-neon"}}`)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on recursive orchestrator planner, got %d %s", badRec.Code, badRec.Body.String())
	}

	// Putting Orchestrator config on a non-Orchestrator model fails closed.
	badNonOrch := request(s, http.MethodPut, "/api/v1/model-config/purposes/agent.new",
		`{"revision":0,"provider":"launcher.agy","model":"gemini-4-neon-high","orchestrator":{"planner":"gemini-4-neon-xhigh"}}`)
	if badNonOrch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on orchestrator with non-orchestrator model, got %d %s", badNonOrch.Code, badNonOrch.Body.String())
	}

	// Putting non-empty Effort on an Orchestrator model fails closed.
	badEffort := request(s, http.MethodPut, "/api/v1/model-config/purposes/agent.new",
		`{"revision":0,"provider":"launcher.agy","model":"gemini-pro-orchestrator-neon","effort":"high"}`)
	if badEffort.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on effort with orchestrator model, got %d %s", badEffort.Code, badEffort.Body.String())
	}

	// Saving valid Orchestrator override succeeds; switching away to non-Orchestrator model clears orchestrator.
	okPut := request(s, http.MethodPut, "/api/v1/model-config/purposes/agent.new",
		`{"revision":0,"provider":"launcher.agy","model":"gemini-pro-orchestrator-neon","orchestrator":{"planner":"gemini-4-argon-xhigh","executor":"gemini-4-hydrogen-high"}}`)
	if okPut.Code != http.StatusOK {
		t.Fatalf("PUT orchestrator = %d %s", okPut.Code, okPut.Body.String())
	}

	// applyModel forwards orchestrator and drops effort for Orchestrator model.
	params := map[string]any{"effort": "high"}
	if err := s.ApplyModel(ctx, "agent.new", params); err != nil {
		t.Fatalf("applyModel: %v", err)
	}
	if _, hasEffort := params["effort"]; hasEffort {
		t.Fatalf("expected effort omitted for Orchestrator model, got %v", params["effort"])
	}
	gotOrch, _ := params["orchestrator"].(*proto.OrchestratorConfig)
	if gotOrch == nil || gotOrch.Planner != "gemini-4-argon-xhigh" || gotOrch.Executor != "gemini-4-hydrogen-high" {
		t.Fatalf("applyModel orchestrator = %+v", params["orchestrator"])
	}

	// Switching to a non-Orchestrator model clears orchestrator on apply and on save.
	switchParams := map[string]any{"model": "gemini-4-neon-high"}
	if err := s.ApplyModel(ctx, "agent.new", switchParams); err != nil {
		t.Fatalf("applyModel switch: %v", err)
	}
	if _, hasOrch := switchParams["orchestrator"]; hasOrch {
		t.Fatalf("expected orchestrator cleared when switching model, got %v", switchParams["orchestrator"])
	}

	clearPut := request(s, http.MethodPut, "/api/v1/model-config/purposes/agent.new",
		`{"revision":1,"model":"gemini-4-neon-high"}`)
	if clearPut.Code != http.StatusOK {
		t.Fatalf("PUT non-orchestrator model = %d %s", clearPut.Code, clearPut.Body.String())
	}
	if rec, err := s.ModelRecord(ctx, "agent.new"); err != nil || !(&rec.Binding.Orchestrator).Empty() {
		t.Fatalf("expected orchestrator cleared in record, got %+v err=%v", rec.Binding, err)
	}

	// Profile tier validation + applyStartTier + resolveProfileTierBinding.
	tiers := map[string]ModelTier{
		"orch": {
			Launcher:     "agy",
			Model:        "gemini-pro-orchestrator-neon",
			Orchestrator: proto.OrchestratorConfig{Planner: "gemini-4-neon-xhigh", Executor: "gemini-4-hydrogen-high"},
		},
	}
	if err := CheckModelTiers(tiers); err != nil {
		t.Fatalf("checkModelTiers valid: %v", err)
	}
	badTiers := map[string]ModelTier{
		"bad": {
			Launcher: "agy",
			Model:    "gemini-pro-orchestrator-neon",
			Effort:   "high",
		},
	}
	if err := CheckModelTiers(badTiers); err == nil {
		t.Fatal("expected checkModelTiers to reject effort on Orchestrator tier")
	}
	storeProfiles(t, st, ModelProfile{
		ID:    "orch-profile",
		Name:  "Orch Profile",
		Tiers: tiers,
	})
	if _, err := s.ApplyModelProfile(ctx, "orch-profile", ProfileActor{}); err != nil {
		t.Fatalf("applyModelProfile: %v", err)
	}
	pick, err := s.PickTierCandidate(ctx, "orch", TierFacts{})
	if err != nil {
		t.Fatalf("pickTierCandidate: %v", err)
	}
	if pick.Tier.Orchestrator.Planner != "gemini-4-neon-xhigh" || pick.Tier.Orchestrator.Executor != "gemini-4-hydrogen-high" {
		t.Fatalf("tier orchestrator = %+v", pick.Tier.Orchestrator)
	}

	// pin_resolved freezes concrete orchestrator on capture.
	if err := st.PutSetting(ctx, ModelRecordKey("assistant"), ModelRecord{
		Revision: 0,
		Binding:  assistantwire.ModelBinding{Provider: "launcher.agy", Model: "gemini-pro-orchestrator-neon"},
	}); err != nil {
		t.Fatal(err)
	}
	capRes := request(s, http.MethodPut, "/api/v1/model-profiles/pinned-orch", `{"revision":1,"name":"Pinned Orch","capture":true,"pin_resolved":true}`)
	if capRes.Code != http.StatusOK {
		t.Fatalf("capture pin_resolved = %d %s", capRes.Code, capRes.Body.String())
	}
	profs := profilesOf(t, s)
	idx := slices.IndexFunc(profs.Profiles, func(p ModelProfileView) bool { return p.ID == "pinned-orch" })
	if idx < 0 {
		t.Fatal("pinned-orch profile missing")
	}
	pinnedOrch := profs.Profiles[idx].Purposes["assistant"].Orchestrator
	if pinnedOrch.Planner != "gemini-4-neon-xhigh" || pinnedOrch.Executor != "gemini-4-hydrogen-medium" {
		t.Fatalf("pinned assistant orchestrator = %+v", pinnedOrch)
	}

	// API purpose running on launcher.agy forwards orchestrator through apiConfig -> ModelRunParams.
	apiCfg, err := s.ApiConfig(ctx, assistantwire.ModelBinding{
		Provider:     "launcher.agy",
		Model:        "gemini-pro-orchestrator-neon",
		Effort:       "high",
		Orchestrator: proto.OrchestratorConfig{Planner: "gemini-4-neon-xhigh", Executor: "gemini-4-hydrogen-high"},
	})
	if err != nil {
		t.Fatalf("apiConfig: %v", err)
	}
	if apiCfg.ReasoningEffort != "" || apiCfg.OrchestratorPlanner != "gemini-4-neon-xhigh" || apiCfg.OrchestratorExecutor != "gemini-4-hydrogen-high" {
		t.Fatalf("unexpected apiConfig: %+v", apiCfg)
	}
}

func TestOrchestratorColdProbeAgySettings(t *testing.T) {
	s, f, st := modelService(t)
	ctx := context.Background()
	f.hello.Models.Launchers = map[string][]assistantwire.ConfiguredLauncher{
		"server": {{Launcher: proto.Launcher{Name: "agy", Agent: "agy"}, AgentType: "agy"}},
	}
	f.zshrc = map[string][]proto.Launcher{
		"server": {{Name: "agy", Agent: "agy", Source: "zshrc"}},
	}
	f.answerNode("agy.settings", func(_ string, _ json.RawMessage) (any, error) {
		return map[string]any{
			"settings": []map[string]any{
				{"key": "model", "value": "gemini-pro-orchestrator-neon"},
				{"key": "orchestrator.planner", "value": "gemini-4-neon-xhigh"},
				{"key": "orchestrator.executor", "value": "gemini-4-hydrogen-medium"},
			},
		}, nil
	})
	if err := st.PutSetting(ctx, ModelRecordKey("agent.new"), ModelRecord{
		Revision: 0,
		Binding:  assistantwire.ModelBinding{Provider: "launcher.agy"},
	}); err != nil {
		t.Fatal(err)
	}
	r := request(s, http.MethodGet, "/api/v1/model-config", "")
	if r.Code != http.StatusOK {
		t.Fatalf("GET /model-config = %d %s", r.Code, r.Body.String())
	}
	agentNew := purposeOf(t, s, "agent.new")
	if agentNew.EffectiveResolved == nil || agentNew.EffectiveResolved.Orchestrator == nil ||
		agentNew.EffectiveResolved.Model != "gemini-pro-orchestrator-neon" ||
		agentNew.EffectiveResolved.Orchestrator.Planner != "gemini-4-neon-xhigh" ||
		agentNew.EffectiveResolved.Orchestrator.Executor != "gemini-4-hydrogen-medium" ||
		agentNew.EffectiveResolved.Effort != "" {
		t.Fatalf("unexpected cold-probed agent.new resolved: %+v", agentNew.EffectiveResolved)
	}
}

func TestOrchestratorBuiltInClaudeAPIAndMultiAgy(t *testing.T) {
	s, _, _ := modelService(t)
	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Kind: "launcher", Name: "agy-work", Agent: "agy", BaseURL: "https://agy.example.invalid"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Kind: "api", Name: "api-provider", API: "messages", Model: "api-default", BaseURL: "https://api.example.invalid"}},
	)

	// Unmanaged built-in launcher.claude rejects orchestrator on PATCH/PUT.
	badClaude := request(s, http.MethodPatch, "/api/v1/model-config/purposes/agent.new",
		`{"revision":0,"provider":"launcher.claude","model":"gemini-pro-orchestrator-neon","orchestrator":{"planner":"gemini-4-neon-xhigh"}}`)
	if badClaude.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on built-in launcher.claude orchestrator, got %d %s", badClaude.Code, badClaude.Body.String())
	}

	// API provider rejects orchestrator even on an API purpose.
	badAPI := request(s, http.MethodPatch, "/api/v1/model-config/purposes/kb",
		`{"revision":0,"provider":"launcher.api-provider","model":"gemini-pro-orchestrator-neon","orchestrator":{"planner":"gemini-4-neon-xhigh"}}`)
	if badAPI.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on API provider orchestrator, got %d %s", badAPI.Code, badAPI.Body.String())
	}

	// Custom-named managed agy wrapper accepts valid orchestrator on PATCH.
	okMultiAgy := request(s, http.MethodPatch, "/api/v1/model-config/purposes/agent.new",
		`{"revision":0,"provider":"launcher.agy-work","model":"gemini-pro-orchestrator-neon","orchestrator":{"planner":"gemini-4-neon-xhigh"}}`)
	if okMultiAgy.Code != http.StatusOK {
		t.Fatalf("expected 200 on custom agy-work wrapper, got %d %s", okMultiAgy.Code, okMultiAgy.Body.String())
	}
}
