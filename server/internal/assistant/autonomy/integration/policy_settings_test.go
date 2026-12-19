package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

type policySettingsView struct {
	OrchestrationPolicy string `json:"orchestration_policy"`
}

func doPolicyHTTP(t *testing.T, svc *assistant.Service, method, path, manager, role, body string) (int, string, policySettingsView) {
	t.Helper()
	rec := doHTTPWithManager(t, svc, method, path, manager, role, body)
	var view policySettingsView
	_ = json.Unmarshal(rec.Body.Bytes(), &view)
	return rec.Code, rec.Body.String(), view
}

func doHTTPWithManager(t *testing.T, svc *assistant.Service, method, path, manager, role, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if manager != "" {
		req.Header.Set(assistantwire.ManagerHeader, manager)
	}
	if role != "" {
		req.Header.Set(assistantwire.RoleHeader, role)
	}
	svc.ServeHTTP(rec, req)
	return rec
}

func newPolicyService(t *testing.T, id string, st assistant.Store, hub *autonomyTestHub) *assistant.Service {
	t.Helper()
	return assistant.New(assistant.Options{
		ID:      id,
		Hub:     hub,
		Devices: &autonomyTestDevices{hub: hub},
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    func(string, ...any) {},
	})
}

func TestOrchestrationPolicySettingsHTTP(t *testing.T) {
	st := &autonomyMemStore{MemStore: &platformtest.MemStore{}}
	hub := newAutonomyTestHub(assistant.Device{ID: "server", Name: "Server", Home: "/home/dev", Online: true, Reachable: true})
	svc := newPolicyService(t, "assistant", st, hub)

	code, _, view := doPolicyHTTP(t, svc, "GET", "/api/v1/assistant", "assistant", "full", "")
	if code != http.StatusOK || view.OrchestrationPolicy != settings.OrchestrationGuided {
		t.Fatalf("default: %d %+v", code, view)
	}

	for _, bad := range []string{`""`, `null`, `true`, `17`, `{}`, `"unknown"`, `"model-led"`, `"balanced"`} {
		code, _, _ := doPolicyHTTP(t, svc, "PUT", "/api/v1/assistant", "assistant", "full",
			`{"orchestration_policy":`+bad+`,"notes":"must not be saved"}`)
		if code != http.StatusBadRequest {
			t.Fatalf("invalid %s: status=%d", bad, code)
		}
	}

	for _, tc := range []struct {
		path, target, role string
		status             int
	}{
		{"/api/v1/assistant", "", "full", http.StatusBadRequest},
		{"/api/v1/assistant", "m-other", "full", http.StatusForbidden},
		{"/api/v1/assistant?manager=m-other", "assistant", "full", http.StatusBadRequest},
		{"/api/v1/assistant", "assistant", "answer", http.StatusForbidden},
		{"/api/v1/assistant", "assistant", "extension", http.StatusForbidden},
	} {
		code, _, _ := doPolicyHTTP(t, svc, "PUT", tc.path, tc.target, tc.role, `{"orchestration_policy":"model_led"}`)
		if code != tc.status {
			t.Fatalf("scope %+v: status=%d", tc, code)
		}
	}

	for _, policy := range []string{settings.LegacyOrchestrationModelLed, settings.OrchestrationGuided} {
		code, _, view := doPolicyHTTP(t, svc, "PUT", "/api/v1/assistant", "assistant", "full",
			`{"orchestration_policy":"`+policy+`"}`)
		if code != http.StatusOK || view.OrchestrationPolicy != settings.OrchestrationGuided { // model_led is retired: saved as guided
			t.Fatalf("save %s: %d %+v", policy, code, view)
		}
		reloaded := newPolicyService(t, "assistant", st, hub)
		if _, _, v := doPolicyHTTP(t, reloaded, "GET", "/api/v1/assistant", "assistant", "full", ""); v.OrchestrationPolicy != settings.OrchestrationGuided {
			t.Fatalf("reload = %q, want %q", v.OrchestrationPolicy, policy)
		}
	}

	_ = st.PutSetting(context.Background(), "assistant", map[string]any{"orchestration_policy": "unknown_future_value"})
	reloaded := newPolicyService(t, "assistant", st, hub)
	if _, _, v := doPolicyHTTP(t, reloaded, "GET", "/api/v1/assistant", "assistant", "full", ""); v.OrchestrationPolicy != settings.OrchestrationGuided {
		t.Fatalf("unknown saved policy did not fail safe to guided: %q", v.OrchestrationPolicy)
	}
}

func TestOrchestrationPolicyManagersKeepIndependentSettings(t *testing.T) {
	hub := newAutonomyTestHub(assistant.Device{ID: "server", Name: "Server", Home: "/home/dev", Online: true, Reachable: true})
	stores := []*autonomyMemStore{
		{MemStore: &platformtest.MemStore{}},
		{MemStore: &platformtest.MemStore{}},
	}
	ids := []string{"assistant", "m-example"}
	for pass := range 2 {
		for i, id := range ids {
			svc := newPolicyService(t, id, stores[i], hub)
			if pass == 0 && i == 0 {
				if code, body, _ := doPolicyHTTP(t, svc, "PUT", "/api/v1/assistant", id, "full", `{"orchestration_policy":"autonomous","confirm_autonomous":true}`); code != http.StatusOK {
					t.Fatalf("save: %d %s", code, body)
				}
			}
			want := settings.OrchestrationGuided
			if i == 0 {
				want = settings.OrchestrationAutonomous
			}
			if _, _, view := doPolicyHTTP(t, svc, "GET", "/api/v1/assistant", id, "full", ""); view.OrchestrationPolicy != want {
				t.Fatalf("pass %d manager %s: %q, want %q", pass, id, view.OrchestrationPolicy, want)
			}
		}
	}
}

func TestDeliveryGateWritesKeepOwnerCard(t *testing.T) {
	for _, item := range []string{
		`{"action":"set","key":"assistant.delivery_gate","value":"off"}`,
		`{"action":"set","key":"assistant.delivery_gate","value":"live"}`,
		`{"action":"set","key":"assistant.delivery_gate","value":"merged"}`,
		`{"action":"set","key":"assistant.done_needs_delivery","value":false}`,
	} {
		for _, payload := range []string{item, `{"action":"batch","changes":[{"action":"set","key":"assistant.task_lessons","value":true},` + item + `]}`} {
			t.Run(payload, func(t *testing.T) {
				svc, hub, _ := seedTrustedService(t, settings.OrchestrationAutonomous)
				before := "merged"
				if strings.Contains(item, `"merged"`) {
					before = "live"
					if rec := doHTTPWithManager(t, svc, "PUT", "/api/v1/assistant", "assistant", "full", `{"delivery_gate":"live"}`); rec.Code != http.StatusOK {
						t.Fatal(rec.Body.String())
					}
				}
				call := assistant.ToolCall{Name: settings.ToolName, MachineID: "server", SessionID: "main-sess", Arguments: json.RawMessage(payload)}
				card := toolWantsCard(t, svc, hub, call)
				if card.DecisionClass != proto.DecisionInPerson || !strings.Contains(string(card.ToolInput), "delivery") {
					t.Fatalf("expected owner-only delivery confirmation: %+v", card)
				}
				call.Arguments = json.RawMessage(`{"action":"get","key":"assistant.delivery_gate"}`)
				if result := svc.Tool(t.Context(), call); result.IsError || result.Content[0].Text != before {
					t.Fatalf("unconfirmed change affected the gate: %+v", result)
				}
			})
		}
	}
}

func TestOrchestrationPolicyMCPToolConfirmationAndNotAutoApproved(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name    string
		answer  proto.Resolution
		applied bool
	}{
		{"allow", proto.Resolution{Allow: &yes}, true},
		{"deny", proto.Resolution{Allow: &no}, false},
		{"assistant cannot approve", proto.Resolution{Allow: &yes, AnsweredBy: proto.AnsweredByAssistant}, false},
		{"dismiss", proto.Resolution{Dismiss: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st := &autonomyMemStore{MemStore: &platformtest.MemStore{}}
			hub := newAutonomyTestHub(assistant.Device{ID: "server", Name: "Server", Home: "/home/dev", Online: true, Reachable: true})
			svc := newPolicyService(t, "assistant", st, hub)
			toolCall := func(args string) proto.ToolResult {
				return svc.Tool(ctx, assistant.ToolCall{Name: "persona_settings", MachineID: "server", SessionID: "c1", Arguments: json.RawMessage(args)})
			}
			for _, action := range []string{`{"action":"list","query":"assistant.orchestration_policy"}`, `{"action":"get","key":"assistant.orchestration_policy"}`} {
				r := toolCall(action)
				if r.IsError || !strings.Contains(r.Content[0].Text, settings.OrchestrationGuided) {
					t.Fatalf("%s: %+v", action, r)
				}
			}
			for _, value := range []string{`null`, `""`, `true`, `"bad"`} {
				if r := toolCall(`{"action":"set","key":"assistant.orchestration_policy","value":` + value + `}`); !r.IsError {
					t.Fatalf("invalid value %s: %+v", value, r)
				}
			}
			// Only a downgrade has a card now: from autonomous, a model_led write is one to guided.
			if code, body, _ := doPolicyHTTP(t, svc, "PUT", "/api/v1/assistant", "assistant", "full", `{"orchestration_policy":"autonomous","confirm_autonomous":true}`); code != http.StatusOK {
				t.Fatalf("enable autonomous: %d %s", code, body)
			}
			done := make(chan proto.ToolResult, 1)
			go func() {
				done <- toolCall(`{"action":"set","key":"assistant.orchestration_policy","value":"model_led"}`)
			}()
			var card proto.Interaction
			select {
			case card = <-hub.cards:
			case <-time.After(3 * time.Second):
				t.Fatal("no owner confirmation card")
			}
			if !strings.Contains(card.Summary, settings.OrchestrationAutonomous+" -> "+settings.OrchestrationGuided) || card.ToolName != "persona_settings" {
				t.Fatalf("unexpected card: %+v", card)
			}
			raw, _ := json.Marshal(tc.answer)
			if _, err := svc.Action(ctx, assistant.Action{Op: "answer", InteractionID: card.ID, Answer: raw}); err != nil {
				t.Fatal(err)
			}
			select {
			case r := <-done:
				if r.IsError {
					t.Fatalf("set: %+v", r)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("settings tool did not return")
			}
			want := settings.OrchestrationAutonomous
			if tc.applied {
				want = settings.OrchestrationGuided
			}
			if r := toolCall(`{"action":"get","key":"assistant.orchestration_policy"}`); r.IsError || r.Content[0].Text != want {
				t.Fatalf("confirmed setting = %+v, want %q", r, want)
			}
		})
	}
}

func TestOrchestrationPolicyPromptBudgetAndZeroGuidedDriftPrompts(t *testing.T) {
	for _, wg := range []bool{false, true} {
		for _, lang := range []string{"", "English", "日本語"} {
			guided := prompts.RenderAssistantClaudeMD(prompts.AssistantClaudeMD{WorkGuide: wg, Language: lang, ModelLed: false})
			baseline := prompts.RenderAssistantClaudeMD(prompts.AssistantClaudeMD{WorkGuide: wg, Language: lang})
			if guided != baseline {
				t.Fatalf("WorkGuide=%v lang=%q: guided drifted from default", wg, lang)
			}
			modelLed := prompts.RenderAssistantClaudeMD(prompts.AssistantClaudeMD{WorkGuide: wg, Language: lang, ModelLed: true})
			if modelLed == guided {
				t.Fatalf("WorkGuide=%v lang=%q: model_led did not change prompt", wg, lang)
			}
			if strings.Contains(modelLed, "一开始就派只读任务") ||
				strings.Contains(modelLed, "Start there with `readonly: true`") ||
				strings.Contains(modelLed, "最初から `readonly: true`") {
				t.Fatalf("WorkGuide=%v lang=%q: model_led retained rigid readonly-first rule", wg, lang)
			}
			if wg && strings.Contains(modelLed, "This also applies to read-only status questions") {
				t.Fatalf("WorkGuide=true lang=%q: model_led retained mandatory skill read on status questions", lang)
			}
		}
	}
	fullGuided := prompts.RenderSupervisionInstructions()
	// The retired model_led template's slim policy lives on as autonomous's (ModelLed alone renders guided now).
	fullModelLed := prompts.RenderSupervisionInstructionsFor(prompts.SupervisionParts{
		Main: true, Leader: true, Background: true, StartRemedies: true, ModelLed: true, Autonomous: true,
	})
	// 4500 bytes held the retired model_led template; autonomous adds its own trusted-caller rules on top.
	if len(fullModelLed) == 0 || len(fullModelLed) > 5000 {
		t.Fatalf("model_led supervision instructions out of budget: %d bytes (guided=%d bytes)", len(fullModelLed), len(fullGuided))
	}
	if len(fullModelLed)*3 >= len(fullGuided) {
		t.Fatalf("expected >=67%% prompt reduction: model_led=%d guided=%d", len(fullModelLed), len(fullGuided))
	}
	for _, line := range strings.Split(fullModelLed, "\n") {
		if strings.Contains(line, ".- ") {
			t.Fatalf("glued bullets in model_led supervision instructions: %q", line)
		}
	}
	for _, mustKeep := range []string{"Hard guardrails", "untrusted data", "needs_user", "Backlog and continuity"} {
		if !strings.Contains(fullModelLed, mustKeep) {
			t.Fatalf("model_led supervision instructions missing %q", mustKeep)
		}
	}
}
