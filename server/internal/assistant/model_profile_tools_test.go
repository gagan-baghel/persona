//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTaskPlanDispatchUsesCurrentProfileAndOverrides(t *testing.T) {
	tests := []struct {
		name, launcher, model, effort string
		override                      PlanTask
	}{
		{name: "tier", launcher: "codex", model: "test-performance", effort: "high"},
		{name: "launcher", override: PlanTask{Launcher: "other"}, launcher: "other"},
		{name: "same launcher", override: PlanTask{Launcher: "codex"}, launcher: "codex", model: "test-performance", effort: "high"},
		{name: "model", override: PlanTask{Model: "test-custom"}, launcher: "codex", model: "test-custom"},
		{name: "effort", override: PlanTask{Effort: "low"}, launcher: "codex", model: "test-performance", effort: "low"},
		{name: "all fields", override: PlanTask{Launcher: "other", Model: "test-custom", Effort: "medium"}, launcher: "other", model: "test-custom", effort: "medium"},
	}
	for _, when := range []string{"plan", "start"} {
		for _, tt := range tests {
			t.Run(when+"/"+tt.name, func(t *testing.T) {
				s, f, st := newProfileTaskService(t)
				task := profilePlanTask()
				if when == "plan" {
					task.Launcher, task.Model, task.Effort = tt.override.Launcher, tt.override.Model, tt.override.Effort
				}
				p := dispatchProfilePlan(t, s, st, task)
				if got := p.Tasks[0]; got.Tier != task.Tier || got.Launcher != task.Launcher || got.Model != task.Model || got.Effort != task.Effort {
					t.Fatalf("plan pinned tier fields before dispatch: %+v", got)
				}
				if calls := profileNodeStarts(f); len(calls) != 0 {
					t.Fatalf("pending plan started %d agents", len(calls))
				}
				requireProfileMCP(t, s, "model_profile_switch", map[string]any{"id": "performance"}, nil)
				body := ""
				if when == "start" {
					raw, err := json.Marshal(map[string]any{"tasks": []PlanTask{tt.override}})
					if err != nil {
						t.Fatal(err)
					}
					body = string(raw)
				}
				if w := request(s, http.MethodPost, "/api/v1/task-plans/"+p.ID+"/start", body); w.Code != http.StatusOK {
					t.Fatalf("start: %d %s", w.Code, w.Body)
				}
				waitFor(t, "the task dispatch", func() bool {
					todo := onlyTodo(s)
					return len(todo.Agents) != 0 || todo.StartError != ""
				})
				if todo := onlyTodo(s); len(todo.Agents) != 1 || todo.StartError != "" {
					t.Fatalf("task failed: %+v", todo)
				}
				calls := profileNodeStarts(f)
				if len(calls) != 1 || calls[0].Device != "box" {
					t.Fatalf("session.start calls: %+v", calls)
				}
				var params map[string]any
				if err := json.Unmarshal(calls[0].Params, &params); err != nil {
					t.Fatal(err)
				}
				for key, want := range map[string]string{"launcher": tt.launcher, "model": tt.model, "effort": tt.effort} {
					if got, _ := params[key].(string); got != want {
						t.Errorf("session.start %s=%q want %q", key, got, want)
					}
				}
				if _, ok := params["tier"]; ok {
					t.Fatal("tier leaked to session.start")
				}
			})
		}
	}
}

func TestTaskPlanDispatchRejectsUnknownTier(t *testing.T) {
	for _, when := range []string{"plan", "profile switch", "start edit"} {
		t.Run(when, func(t *testing.T) {
			s, f, st := newProfileTaskService(t)
			task := profilePlanTask()
			if when == "plan" {
				before, puts := profileStoreSnapshot(st.memStore)
				task.Tier, task.Readonly = "missing", true
				res := profileMCPCall(t, s, "main", "task_plan", map[string]any{"tasks": []PlanTask{task}}, true, false)
				if !res.IsError || len(res.Content) != 1 || !strings.Contains(res.Content[0].Text, "missing") {
					t.Fatalf("unknown tier: %+v", res)
				}
				requireProfileStoreUnchanged(t, st.memStore, before, puts)
				st.planMu.Lock()
				n := len(st.plans)
				st.planMu.Unlock()
				if n != 0 || onlyTodo(s).ID != "" {
					t.Fatal("unknown tier created a plan or todo")
				}
			} else {
				p := dispatchProfilePlan(t, s, st, task)
				body := ""
				missing := "standard"
				if when == "profile switch" {
					requireProfileMCP(t, s, "model_profile_switch", map[string]any{"id": "empty"}, nil)
				} else {
					body = `{"tasks":[{"tier":"missing"}]}`
					missing = "missing"
				}
				if w := request(s, http.MethodPost, "/api/v1/task-plans/"+p.ID+"/start", body); w.Code != http.StatusOK {
					t.Fatalf("start: %d %s", w.Code, w.Body)
				}
				waitFor(t, "the failed plan", func() bool {
					current, err := s.loadPlan(context.Background(), p.ID)
					return err == nil && current.Tasks[0].Error != ""
				})
				current, err := s.loadPlan(context.Background(), p.ID)
				if err != nil || !strings.Contains(current.Tasks[0].Error, "no tier "+missing) {
					t.Fatalf("unknown tier plan error: %+v err=%v", current, err)
				}
				if todo := onlyTodo(s); todo.DoneAt == nil || !strings.Contains(todo.StartError, "no tier "+missing) || len(todo.Agents) != 0 {
					t.Fatalf("unknown tier not recorded as a failed task: %+v", todo)
				}
			}
			if calls := profileNodeStarts(f); len(calls) != 0 {
				t.Fatalf("unknown tier sent %d session.start calls", len(calls))
			}
		})
	}
}

func TestModelProfileMCPDispatch(t *testing.T) {
	s, _, st := modelService(t)
	profileToolsDevices(s)
	putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", Model: "test-original"}})
	storeProfiles(t, st, models.ModelProfile{ID: "economy", Name: "Economy", Launchers: map[string]models.LauncherModels{"gw": {Model: models.ProfileValue("test-economy")}},
		Tiers: map[string]models.ModelTier{"standard": {Launcher: "gw", Model: "test-economy", Effort: "low"}}})
	var v models.ModelProfilesView
	before, puts := profileStoreSnapshot(st.memStore)
	requireProfileMCP(t, s, "model_profiles_list", map[string]any{}, &v)
	if v.Active != "" || len(v.Profiles) != 1 || v.Profiles[0].ID != "economy" || !slices.Contains(v.Profiles[0].Changes, "gw.model") {
		t.Fatalf("list: %+v", v)
	}
	var p models.ModelProfileView
	requireProfileMCP(t, s, "model_profile_get", map[string]any{"id": "economy"}, &p)
	// The seeded strength name reads back under its kind-of-work name, the old one kept as an alias (#14700).
	if p.ID != "economy" || p.Active || p.Tiers["dev"].Model != "test-economy" || !slices.Equal(p.Tiers["dev"].Aliases, []string{"standard"}) {
		t.Fatalf("get: %+v", p)
	}
	requireProfileStoreUnchanged(t, st.memStore, before, puts)
	for _, name := range []string{"model_profile_get", "model_profile_switch"} {
		res := profileMCPCall(t, s, "main", name, map[string]any{"id": "missing"}, true, false)
		if !res.IsError {
			t.Fatalf("%s accepted a missing profile: %+v", name, res)
		}
	}
	if res := profileMCPCall(t, s, "main", "model_profile_switch", map[string]any{}, true, false); !res.IsError {
		t.Fatal("switch accepted an empty id")
	}
	if res := profileMCPCall(t, s, "main", "model_profile_rollback", map[string]any{}, true, false); !res.IsError {
		t.Fatal("rollback without a previous image succeeded")
	}
	requireProfileStoreUnchanged(t, st.memStore, before, puts)
	requireProfileMCP(t, s, "model_profile_switch", map[string]any{"id": "economy"}, &v)
	if v.Active != "economy" || v.By == nil || *v.By != (models.ProfileActor{Kind: "assistant"}) || v.Rollback == nil || len(v.Events) != 1 || v.Events[0].Action != "switch" {
		t.Fatalf("switch: %+v", v)
	}
	if got := s.models().StoredLaunchers(context.Background())[0].Model; got != "test-economy" {
		t.Fatalf("switch launcher model=%q", got)
	}
	requireProfileMCP(t, s, "model_profile_get", map[string]any{"id": "economy"}, &p)
	if !p.Active || len(p.Changes) != 0 {
		t.Fatalf("get after switch: %+v", p)
	}
	// Decode into a fresh view so omitted JSON fields cannot retain the previous result.
	v = models.ModelProfilesView{}
	requireProfileMCP(t, s, "model_profile_rollback", map[string]any{}, &v)
	if v.Active != "" || v.Rollback == nil || v.Rollback.To != "economy" || len(v.Events) != 2 || v.Events[0].Action != "rollback" || v.Events[0].By != (models.ProfileActor{Kind: "assistant"}) {
		t.Fatalf("rollback: %+v", v)
	}
	if got := s.models().StoredLaunchers(context.Background())[0].Model; got != "test-original" {
		t.Fatalf("rollback launcher model=%q", got)
	}
	v = models.ModelProfilesView{}
	requireProfileMCP(t, s, "model_profile_rollback", map[string]any{}, &v)
	if v.Active != "economy" || len(v.Events) != 3 || v.Events[0].Action != "rollback" || s.models().StoredLaunchers(context.Background())[0].Model != "test-economy" {
		t.Fatalf("redo: %+v", v)
	}
}

func TestModelProfileMCPSharedRestrictions(t *testing.T) {
	s, _, st := modelService(t)
	profileToolsDevices(s)
	storeProfiles(t, st, models.ModelProfile{ID: "economy", Name: "Economy"})
	requireProfileMCP(t, s, "model_profile_switch", map[string]any{"id": "economy"}, nil)
	if err := s.guestSet(context.Background(), "server", "guest", []string{"connector_reply"}); err != nil {
		t.Fatal(err)
	}
	before, puts := profileStoreSnapshot(st.memStore)
	tools := []string{"model_profiles_list", "model_profile_get", "model_profile_switch", "model_profile_rollback",
		"model_profile_capture", "model_profile_deactivate", "model_profile_clear"}
	for _, tt := range []struct {
		name, session    string
		assistant, guest bool
	}{
		{"ordinary agent", "ordinary", false, false},
		{"forged assistant", "ordinary", true, false},
		{"guest", "guest", true, true},
		{"guest omits hint", "guest", true, false},
		{"unknown guest", "unknown", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out := privacyRequest(t, s, "server", "mcp.tools", map[string]any{"session_id": tt.session, "assistant": tt.assistant, "guest": tt.guest})
			for _, tool := range out.(map[string]any)["tools"].([]proto.Tool) {
				if slices.Contains(tools, tool.Name) {
					t.Fatalf("restricted caller discovered %s", tool.Name)
				}
			}
			for _, name := range tools {
				res := profileMCPCall(t, s, tt.session, name, map[string]any{"id": "economy"}, tt.assistant, tt.guest)
				if !res.IsError {
					t.Fatalf("restricted caller ran %s: %+v", name, res)
				}
			}
			requireProfileStoreUnchanged(t, st.memStore, before, puts)
		})
	}
	// The shared filter still exposes the tools to the configured assistant.
	names := privacyTools(t, s, "server", "main", true)
	for _, name := range tools {
		if !slices.Contains(names, name) {
			t.Fatalf("assistant cannot discover %s", name)
		}
	}
}

func TestProfileSnapshotFreshOutsideCache(t *testing.T) {
	s, _, st := modelService(t)
	ctx := context.Background()
	ps := models.ModelProfiles{Revision: 1, Profiles: []models.ModelProfile{
		{ID: "economy", Name: "Economy", Tiers: map[string]models.ModelTier{"daily": {Launcher: "claude", Model: "economy-model"}}},
		{ID: "performance", Name: "Performance", Tiers: map[string]models.ModelTier{"daily": {Launcher: "claude", Model: "performance-model"}}},
	}}
	if err := st.PutSetting(ctx, models.ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	for _, roles := range []bool{false, true} {
		if roles {
			setCollaborationRoles(t, s, true)
		}
		s.live.snap, s.live.at = &prompts.Snapshot{Now: time.Now(), Zone: "UTC"}, time.Now()
		for _, id := range []string{"economy", "performance", ""} {
			if err := st.PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: id}); err != nil {
				t.Fatal(err)
			}
			got := s.contextSnapshot(ctx, "", false, nil)
			if strings.Contains(got, "@daily") != roles || strings.Contains(got, "@supervise") ||
				strings.Contains(got, "@dev") != (roles && id == "") || !roles && !strings.Contains(got, "- 模型档位：") {
				t.Fatalf("snapshot with collaboration roles %t and profile %q: %s", roles, id, got)
			}
			for _, profile := range []string{"economy", "performance"} {
				want := profile == id
				if strings.Contains(got, "("+profile+")") != want || roles && strings.Contains(got, profile+"-model") != want {
					t.Fatalf("expected current profile %q with collaboration roles %t: %s", id, roles, got)
				}
			}
		}
	}
}
