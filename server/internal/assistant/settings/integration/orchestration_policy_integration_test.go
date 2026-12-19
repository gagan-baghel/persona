package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

func assistantHTTPRequest(t *testing.T, svc *assistant.Service, method, path, manager, role, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if role != "" {
		req.Header.Set(assistantwire.RoleHeader, role)
	}
	if manager != "" {
		req.Header.Set(assistantwire.ManagerHeader, manager)
	}
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	return rec
}

func readPolicyHTTP(t *testing.T, svc *assistant.Service, manager string) string {
	t.Helper()
	rec := assistantHTTPRequest(t, svc, http.MethodGet, "/api/v1/assistant", manager, "full", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant status=%d body=%s", rec.Code, rec.Body.String())
	}
	var view struct {
		OrchestrationPolicy string `json:"orchestration_policy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view.OrchestrationPolicy
}

// newTwoTierService is a manager over store as the hub hub sees it, as each test here needs it.
func newTwoTierService(t *testing.T, hub *batchTestHub, store assistant.Store) *assistant.Service {
	t.Helper()
	return assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}, Logf: t.Logf})
}

// putPolicyHTTP writes body to PUT /api/v1/assistant and returns the status, the policy and the notice it answered.
func putPolicyHTTP(t *testing.T, svc *assistant.Service, body string) (int, string, string) {
	t.Helper()
	rec := assistantHTTPRequest(t, svc, http.MethodPut, "/api/v1/assistant", "assistant", "full", body)
	var view struct {
		OrchestrationPolicy       string `json:"orchestration_policy"`
		OrchestrationPolicyNotice string `json:"orchestration_policy_notice"`
	}
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, view.OrchestrationPolicy, view.OrchestrationPolicyNotice
}

func TestOrchestrationPolicyTwoTierHTTPGuardrailsAndDowngrade(t *testing.T) {
	hub := newBatchTestHub("en", true, assistant.Device{ID: "server", Name: "Server", Home: "/home/dev", Online: true})
	store := newDurableBatchMemStore()
	svc := newTwoTierService(t, hub, store)

	// Default is conservative guided.
	if got := readPolicyHTTP(t, svc, "assistant"); got != settings.OrchestrationGuided {
		t.Fatalf("default policy = %q, want guided", got)
	}

	// Escalating to autonomous without confirm_autonomous or with confirm_autonomous=false must fail with 400 + stable code.
	for _, body := range []string{
		`{"orchestration_policy":"autonomous"}`,
		`{"orchestration_policy":"autonomous","confirm_autonomous":false}`,
		`{"orchestration_policy":"autonomous","confirm_autonomous":null}`,
	} {
		rec := assistantHTTPRequest(t, svc, http.MethodPut, "/api/v1/assistant", "assistant", "full", body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body=%s: status=%d want 400 body=%s", body, rec.Code, rec.Body.String())
		}
		var errBody struct {
			Code  string `json:"code"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil {
			t.Fatal(err)
		}
		if errBody.Code != settings.CodeAutonomousConfirmRequired || strings.TrimSpace(errBody.Error) == "" {
			t.Fatalf("body=%s: unexpected error payload %+v", body, errBody)
		}
		if got := readPolicyHTTP(t, svc, "assistant"); got != settings.OrchestrationGuided {
			t.Fatalf("policy mutated on rejected request: %q", got)
		}
	}

	// Non-boolean confirm_autonomous fails with 400.
	rec := assistantHTTPRequest(t, svc, http.MethodPut, "/api/v1/assistant", "assistant", "full",
		`{"orchestration_policy":"autonomous","confirm_autonomous":"true"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("non-bool confirm_autonomous: status=%d want 400", rec.Code)
	}

	// Non-full roles and missing/wrong manager headers are blocked even with confirm_autonomous=true.
	for _, tc := range []struct {
		name, path, manager, role string
		wantStatus                int
	}{
		{"missing manager", "/api/v1/assistant", "", "full", http.StatusBadRequest},
		{"wrong manager", "/api/v1/assistant", "other", "full", http.StatusForbidden},
		{"answer role", "/api/v1/assistant", "assistant", "answer", http.StatusForbidden},
		{"extension role", "/api/v1/assistant", "assistant", "extension", http.StatusForbidden},
		{"read role", "/api/v1/assistant", "assistant", "read", http.StatusForbidden},
	} {
		rec := assistantHTTPRequest(t, svc, http.MethodPut, tc.path, tc.manager, tc.role,
			`{"orchestration_policy":"autonomous","confirm_autonomous":true}`)
		if rec.Code != tc.wantStatus {
			t.Fatalf("%s: status=%d want %d body=%s", tc.name, rec.Code, tc.wantStatus, rec.Body.String())
		}
	}

	// Explicit owner confirmation via PUT succeeds and persists across service restart.
	rec = assistantHTTPRequest(t, svc, http.MethodPut, "/api/v1/assistant", "assistant", "full",
		`{"orchestration_policy":"autonomous","confirm_autonomous":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("confirmed autonomous PUT: status=%d body=%s", rec.Code, rec.Body.String())
	}
	svc = newTwoTierService(t, hub, store)
	if got := readPolicyHTTP(t, svc, "assistant"); got != settings.OrchestrationAutonomous {
		t.Fatalf("reloaded policy = %q, want autonomous", got)
	}

	// Unrelated settings edits while in autonomous do not require confirm_autonomous and preserve autonomous.
	rec = assistantHTTPRequest(t, svc, http.MethodPatch, "/api/v1/assistant", "assistant", "full",
		`{"notes":"still autonomous"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("unrelated PATCH while autonomous: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := readPolicyHTTP(t, svc, "assistant"); got != settings.OrchestrationAutonomous {
		t.Fatalf("policy drifted after unrelated PATCH: %q", got)
	}

	// One-click downgrade to guided succeeds WITHOUT confirm_autonomous. The retired model_led, in any case or spacing,
	// is accepted the same way: 200, saved as guided, with orchestration_policy_notice model_led_retired; guided carries
	// no notice.
	for _, target := range []string{settings.OrchestrationGuided, "model_led", "MODEL_LED", " Model_Led "} {
		if code, _, _ := putPolicyHTTP(t, svc, `{"orchestration_policy":"autonomous","confirm_autonomous":true}`); code != http.StatusOK {
			t.Fatalf("re-enable autonomous: status=%d", code)
		}
		code, policy, notice := putPolicyHTTP(t, svc, `{"orchestration_policy":"`+target+`"}`)
		wantNotice := ""
		if target != settings.OrchestrationGuided {
			wantNotice = settings.NoticeModelLedRetired
		}
		if code != http.StatusOK || policy != settings.OrchestrationGuided || notice != wantNotice {
			t.Fatalf("downgrade autonomous -> %q = %d %q notice %q", target, code, policy, notice)
		}
		if got := readPolicyHTTP(t, svc, "assistant"); got != settings.OrchestrationGuided {
			t.Fatalf("after downgrade to %q: policy = %q, want guided", target, got)
		}
	}
	// From guided a model_led write is a 200 no-op with the notice, and an unrelated write carries none.
	if code, policy, notice := putPolicyHTTP(t, svc, `{"orchestration_policy":"model_led"}`); code != http.StatusOK || policy != settings.OrchestrationGuided || notice != settings.NoticeModelLedRetired {
		t.Fatalf("guided -> model_led = %d %q notice %q", code, policy, notice)
	}
	if code, _, notice := putPolicyHTTP(t, svc, `{"notes":"two tiers"}`); code != http.StatusOK || notice != "" {
		t.Fatalf("unrelated PUT = %d notice %q", code, notice)
	}
	var stored map[string]any
	if _, err := store.Setting(context.Background(), "assistant", &stored); err != nil || stored["orchestration_policy"] != settings.OrchestrationGuided {
		t.Fatalf("stored orchestration_policy = %v (%v), want guided", stored["orchestration_policy"], err)
	}
}

func TestOrchestrationPolicyMCPToolCannotEscalateToAutonomous(t *testing.T) {
	ctx := context.Background()
	hub := newBatchTestHub("en", true, assistant.Device{ID: "server", Name: "Server", Home: "/home/dev", Online: true})
	store := newDurableBatchMemStore()
	svc := newTwoTierService(t, hub, store)

	callTool := func(args map[string]any) proto.ToolResult {
		raw, _ := json.Marshal(args)
		return svc.Tool(ctx, assistant.ToolCall{
			Name:      "persona_settings",
			MachineID: "server",
			SessionID: "main-session",
			Arguments: raw,
		})
	}

	// 1. From guided: single set to autonomous must fail with zero cards.
	_, refusalErr := settings.ValidateOrchestrationPolicyToolWrite(json.RawMessage(`"autonomous"`))
	wantZh := i18n.Localize(refusalErr, i18n.ZhHans)
	wantEn := i18n.Localize(refusalErr, i18n.En)
	res := callTool(map[string]any{
		"action": "set",
		"key":    settings.OrchestrationPolicyKey,
		"value":  settings.OrchestrationAutonomous,
	})
	if !res.IsError || len(res.Content) == 0 || (!strings.Contains(res.Content[0].Text, wantZh) && !strings.Contains(res.Content[0].Text, wantEn)) {
		t.Fatalf("guided -> autonomous via MCP must fail clearly with %q or %q, got %+v", wantZh, wantEn, res)
	}
	if got := hub.pendingCardCount(); got != 0 {
		t.Fatalf("expected 0 cards on refused autonomous escalation, got %d", got)
	}
	if got := readPolicyHTTP(t, svc, "assistant"); got != settings.OrchestrationGuided {
		t.Fatalf("policy changed after refused MCP escalation: %q", got)
	}

	// 2. Batch escalation containing autonomous + valid companion change must fail atomically with zero partial writes and zero cards.
	batchRes := callTool(map[string]any{
		"action": "batch",
		"changes": []map[string]any{
			{"action": "set", "key": "assistant.task_lessons", "value": true},
			{"action": "set", "key": settings.OrchestrationPolicyKey, "value": settings.OrchestrationAutonomous},
		},
	})
	if !batchRes.IsError {
		t.Fatalf("batch autonomous escalation must fail, got %+v", batchRes)
	}
	if got := hub.pendingCardCount(); got != 0 {
		t.Fatalf("expected 0 cards on refused batch autonomous escalation, got %d", got)
	}
	if tl := callTool(map[string]any{"action": "get", "key": "assistant.task_lessons"}); tl.Content[0].Text != "false" {
		t.Fatalf("partial write leaked task_lessons=%q", tl.Content[0].Text)
	}

	// 3. Even when the owner has already enabled autonomous via REST, an assistant in autonomous mode
	// still cannot set autonomous via MCP and PR-1 preserves normal owner approval cards for settings changes.
	rec := assistantHTTPRequest(t, svc, http.MethodPut, "/api/v1/assistant", "assistant", "full",
		`{"orchestration_policy":"autonomous","confirm_autonomous":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner enable autonomous: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := callTool(map[string]any{"action": "get", "key": settings.OrchestrationPolicyKey}); got.IsError || got.Content[0].Text != settings.OrchestrationAutonomous {
		t.Fatalf("get while autonomous = %+v, want autonomous", got)
	}
	selfRes := callTool(map[string]any{
		"action": "set",
		"key":    settings.OrchestrationPolicyKey,
		"value":  settings.OrchestrationAutonomous,
	})
	if !selfRes.IsError || hub.pendingCardCount() != 0 {
		t.Fatalf("autonomous assistant self-setting autonomous must fail without cards, got res=%+v cards=%d", selfRes, hub.pendingCardCount())
	}

	// 4. Downgrading autonomous -> model_led via persona_settings is not a hard error: model_led is retired and saved as
	// guided, through the owner's approval card as any downgrade, and the card and the result say so.
	done := make(chan proto.ToolResult, 1)
	go func() {
		done <- callTool(map[string]any{
			"action": "set",
			"key":    settings.OrchestrationPolicyKey,
			"value":  "model_led",
		})
	}()
	var card proto.Interaction
	select {
	case card = <-hub.cards:
	case <-time.After(5 * time.Second):
		t.Fatal("expected owner approval card when downgrading via persona_settings")
	}
	if !strings.Contains(card.Summary, settings.OrchestrationAutonomous+" -> "+settings.OrchestrationGuided) ||
		!strings.Contains(card.Summary, i18n.T(i18n.En, "assistant-settings_tool.model_led_retired_note")) {
		t.Fatalf("unexpected downgrade card summary: %q", card.Summary)
	}
	yes := true
	ansRaw, _ := json.Marshal(proto.Resolution{Allow: &yes})
	if _, err := svc.Action(ctx, assistant.Action{Op: "answer", InteractionID: card.ID, Answer: ansRaw}); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.IsError || !strings.Contains(r.Content[0].Text, "model_led was retired") {
			t.Fatalf("approved downgrade via persona_settings = %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("persona_settings downgrade did not return after approval")
	}
	if got := readPolicyHTTP(t, svc, "assistant"); got != settings.OrchestrationGuided {
		t.Fatalf("after approved downgrade: policy = %q, want guided", got)
	}

	// 5. From guided a model_led write is a no-op that says why, with no card; so is a batch naming it.
	for _, args := range []map[string]any{
		{"action": "set", "key": settings.OrchestrationPolicyKey, "value": " MODEL_LED "},
		{"action": "batch", "changes": []map[string]any{{"action": "set", "key": settings.OrchestrationPolicyKey, "value": "model_led"}}},
	} {
		if r := callTool(args); r.IsError || hub.pendingCardCount() != 0 || !strings.Contains(r.Content[0].Text, "model_led was retired") {
			t.Fatalf("model_led write under guided %v = %+v cards=%d", args, r, hub.pendingCardCount())
		}
	}
	if got := readPolicyHTTP(t, svc, "assistant"); got != settings.OrchestrationGuided {
		t.Fatalf("model_led no-op changed the policy: %q", got)
	}
}

// The model_led bundle is retired: GET is 404 and POST 410, both model_led_retired and neither changes a setting, and
// persona_settings answers its key with the retirement. Two managers keep their own tiers.
func TestOrchestrationPolicyIndependentManagersAndBundleRetired(t *testing.T) {
	hub := newBatchTestHub("en", false, assistant.Device{ID: "server", Name: "Server", Home: "/home/dev", Online: true})
	storeA := newDurableBatchMemStore()
	storeB := newDurableBatchMemStore()
	svcA := assistant.New(assistant.Options{ID: "assistant", Hub: hub, Store: func() assistant.Store { return storeA }, Modules: []modapi.Module{}, Logf: t.Logf})
	svcB := assistant.New(assistant.Options{ID: "work", Hub: hub, Store: func() assistant.Store { return storeB }, Modules: []modapi.Module{}, Logf: t.Logf})

	rec := assistantHTTPRequest(t, svcA, http.MethodPut, "/api/v1/assistant", "assistant", "full",
		`{"orchestration_policy":"autonomous","confirm_autonomous":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable autonomous on assistant: status=%d body=%s", rec.Code, rec.Body.String())
	}
	for _, tc := range []struct {
		svc              *assistant.Service
		method, manager  string
		status           int
		wantPolicyBefore string
	}{
		{svcA, http.MethodGet, "assistant", http.StatusNotFound, settings.OrchestrationAutonomous},
		{svcA, http.MethodPost, "assistant", http.StatusGone, settings.OrchestrationAutonomous},
		{svcB, http.MethodGet, "work", http.StatusNotFound, settings.OrchestrationGuided},
		{svcB, http.MethodPost, "work", http.StatusGone, settings.OrchestrationGuided},
	} {
		got := assistantHTTPRequest(t, tc.svc, tc.method, "/api/v1/assistant/settings/model-led-bundle", tc.manager, "full", `{}`)
		var body struct {
			Code  string `json:"code"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil || got.Code != tc.status ||
			body.Code != settings.NoticeModelLedRetired || strings.TrimSpace(body.Error) == "" {
			t.Fatalf("%s bundle on %s = %d %s", tc.method, tc.manager, got.Code, got.Body.String())
		}
		if p := readPolicyHTTP(t, tc.svc, tc.manager); p != tc.wantPolicyBefore {
			t.Fatalf("%s bundle changed %s's policy to %q", tc.method, tc.manager, p)
		}
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		if msg := i18n.Localize(settings.ErrModelLedBundleRetired, lang); strings.TrimSpace(msg) == "" || msg == "assistant-profile.model_led_bundle_retired" {
			t.Fatalf("bundle retirement message missing for %s", lang)
		}
	}
	res := svcB.Tool(context.Background(), assistant.ToolCall{Name: "persona_settings", MachineID: "server", SessionID: "main-session",
		Arguments: json.RawMessage(`{"action":"get","key":"assistant.model_led_bundle"}`)})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "retired") {
		t.Fatalf("persona_settings get assistant.model_led_bundle = %+v", res)
	}
}
