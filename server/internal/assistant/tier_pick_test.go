//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestTierCandidateStartDefaultsSource(t *testing.T) {
	s, _ := pickerService(t, map[string]models.ModelTier{
		"dev":  {Launcher: "missing", Candidates: []models.TierCandidate{{Launcher: "missing", Model: "m0"}, {Launcher: "fast", Model: "m1"}, {Launcher: "claude", Model: "m2"}}},
		"none": {Launcher: "gone", Candidates: []models.TierCandidate{{Launcher: "gone", Model: "g0"}, {Launcher: "away", Model: "g1"}}},
	})
	ctx := context.Background()
	got, err := s.candidateSource().candidates(ctx, "server", []string{"dev", "none"})
	if err != nil || !got["dev"].Available || got["dev"].Launcher != "fast" || got["none"].Available || got["none"].Launcher != "gone" {
		t.Fatalf("start-defaults candidates: %+v %v", got, err)
	}
}

// A plan task's start on a tier records its dispatch on the plan and one model_routing row for the profile in use.
func TestTaskStartRecordsTheDispatch(t *testing.T) {
	s, f, st := newProfileTaskService(t)
	requireProfileMCP(t, s, "model_profile_switch", map[string]any{"id": "performance"}, nil)
	p := dispatchProfilePlan(t, s, st, profilePlanTask())
	if p.Tasks[0].Dispatch != nil {
		t.Fatalf("a plan not started has a dispatch: %+v", p.Tasks[0].Dispatch)
	}
	if w := request(s, http.MethodPost, "/api/v1/task-plans/"+p.ID+"/start", ""); w.Code != http.StatusOK {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	waitFor(t, "the dispatch record and linked agent", func() bool {
		return len(st.memStore.ModelRoutings()) >= 2 && len(onlyTodo(s).Agents) == 1
	})
	rows := st.memStore.ModelRoutings()
	todo := onlyTodo(s)
	if len(rows) != 2 || len(todo.Agents) != 1 {
		t.Fatalf("rows %+v todo %+v", rows, todo)
	}
	r := rows[0]
	if !r.Active || r.ProfileID != "performance" || r.Tier != "dev" || r.Candidate != 0 || r.Of != 1 || r.Launcher != "codex" ||
		r.Model != "test-performance" || r.Effort != "high" || r.Reason != models.TierReasonOnly || r.TodoID != todo.ID || r.PlanID != p.ID ||
		r.SessionID != todo.Agents[0].SessionID || r.SessionID == "" {
		t.Fatalf("model_routing active row: %+v", r)
	}
	// Inactive profile economy (which has tier standard → dev) gets a trial row; empty (no tiers) writes nothing.
	tr := rows[1]
	if tr.Active || tr.ProfileID != "economy" || tr.Tier != "dev" || tr.Candidate != 0 || tr.Of != 1 || tr.Launcher != "claude" ||
		tr.Model != "test-economy" || tr.Effort != "low" || tr.Reason != models.TierReasonOnly || tr.TodoID != todo.ID || tr.PlanID != p.ID ||
		tr.SessionID != r.SessionID {
		t.Fatalf("model_routing trial row: %+v", tr)
	}
	waitFor(t, "the plan's dispatch", func() bool {
		current, err := s.loadPlan(context.Background(), p.ID)
		return err == nil && current.Tasks[0].Dispatch != nil
	})
	current, _ := s.loadPlan(context.Background(), p.ID)
	if d := current.Tasks[0].Dispatch; d.Tier != "dev" || d.Launcher != "codex" || d.Reason != "only" || current.Tasks[0].Tier != "standard" {
		t.Fatalf("plan dispatch: %+v (task tier %q)", d, current.Tasks[0].Tier)
	}
	if calls := profileNodeStarts(f); len(calls) != 1 {
		t.Fatalf("starts: %d", len(calls))
	}
	// A task_plan call cannot set the hub's dispatch.
	task := profilePlanTask()
	task.Dispatch = &models.TaskDispatch{Tier: "forged", Launcher: "x", Reason: "score"}
	res := profileMCPCall(t, s, "main", "task_plan", map[string]any{"tasks": []PlanTask{task}}, true, false)
	if !res.IsError && len(res.Content) > 0 && strings.Contains(res.Content[0].Text, "forged") {
		t.Fatalf("task_plan: %+v", res)
	}
	st.planMu.Lock()
	defer st.planMu.Unlock()
	for _, row := range st.plans {
		if strings.Contains(string(row.Tasks), "forged") {
			t.Fatalf("a tool call stored a dispatch: %s", row.Tasks)
		}
	}
}

func TestModelProfileTierSettingsRejectExplicitAliasCollision(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := t.Context()
	if _, err := s.models().SaveModelProfile(ctx, nil, "custom", models.ProfileActor{Kind: "hub"}, func(p *models.ModelProfile, _ bool) error {
		p.Name = "Custom"
		p.Tiers = map[string]models.ModelTier{
			"core": {Launcher: "first", Description: "Core", Aliases: []string{"strong", "lead"}},
			"dev":  {Launcher: "codex", Description: "Dev", Aliases: []string{"standard"}},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r := s.Tool(ctx, ToolCall{Name: "persona_settings", MachineID: "server", SessionID: "c1",
		Arguments: json.RawMessage(`{"action":"set","key":"model_profiles.tiers","value":{"tier":"core","aliases":["dev"],"profiles":["custom"]}}`)})
	if !r.IsError || len(s.pendingQuestions()) != 0 {
		t.Fatalf("tier edit setting alias dev on core: %+v", r)
	}
}

// agent_start resolves its tier before the card, which says what the agent runs on (Model Settings' Agents laid over a
// tier that leaves the model to it, as the start does); an unknown tier asks nothing.
func TestAgentStartCardShowsTheTier(t *testing.T) {
	f := healthHub()
	s := newTestService(t, f)
	setSettings(t, s, func(v *Settings) { v.MachineID, v.Main = "server", "main-0000-0000" })
	putTierProfiles(t, s, "economy", map[string]models.ModelTier{"review": {Launcher: "claude", Model: "gw/model-x", Effort: "high"}, "plain": {Launcher: "claude"}}, nil)
	if err := s.store().PutSetting(context.Background(), models.ModelRecordKey("agent.new"), models.ModelRecord{Revision: 1,
		Binding: ModelBinding{Provider: "launcher.claude", Model: "opus-x", Effort: "max"}}); err != nil {
		t.Fatal(err)
	}
	for tier, runs := range map[string]string{"review": "claude · gw/model-x · high", "plain": "claude · opus-x · max"} {
		says := i18n.T(s.lang(context.Background()), "assistant-tools.with_tier", i18n.Args{"tier": tier, "runs": runs})
		answerOutbound(t, s, "sleep-000-0000", "agent_start", says, false)
		out, _ := spaceTool(t, s, "sleep-000-0000", "agent_start", `{"machine":"server","cwd":"/home/me/src/app","prompt":"整理体检报告","tier":"`+tier+`"}`)
		if !strings.Contains(out, "declined") || len(f.starts) != 0 {
			t.Fatalf("agent_start %s: %s, starts %v", tier, out, f.starts)
		}
	}
	out, isErr := spaceTool(t, s, "sleep-000-0000", "agent_start", `{"machine":"server","cwd":"/home/me/src/app","prompt":"x","tier":"missing"}`)
	if !isErr || !strings.Contains(out, "no tier missing") || len(s.pendingQuestions()) != 0 || len(f.starts) != 0 {
		t.Fatalf("unknown tier: %s", out)
	}
}

func TestDeletedProfileInUse(t *testing.T) {
	s, _, _ := modelService(t)
	putTierProfiles(t, s, "gone", map[string]models.ModelTier{"quick": {Launcher: "claude"}}, nil)
	if _, err := s.models().PickTierCandidate(context.Background(), "quick", models.TierFacts{}); err == nil || !strings.Contains(err.Error(), "no longer exists") {
		t.Fatalf("tier: %v", err)
	}
	if got := s.modelProfileContext(context.Background()); got == nil || !got.Gone || got.ID != "gone" {
		t.Fatalf("snapshot: %+v", got)
	}
	setCollaborationRoles(t, s, true)
	if pick, err := s.models().PickTierCandidate(t.Context(), models.SuperviseRole, models.TierFacts{}); err != nil || pick.Tier.Launcher == "" {
		t.Fatalf("supervision role cannot start: %+v, %v", pick, err)
	}
}
