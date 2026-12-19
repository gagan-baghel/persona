package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

type proposalTestHub struct {
	mu           sync.Mutex
	sessions     []proto.Session
	startedCalls int
	broadcasts   []w.Broadcast
	mainConv     string
}

func newProposalTestHub() *proposalTestHub {
	return &proposalTestHub{
		mainConv: "conv_main",
		sessions: []proto.Session{
			{MachineID: "dev-box", SessionID: "conv_main", Assistant: true, Title: "Main", Cwd: "/home/dev/.persona/assistant"},
		},
	}
}

func (h *proposalTestHub) Hello(context.Context) (w.Hello, error) {
	return w.Hello{
		Locale:    "en",
		Owner:     "Owner",
		Assistant: w.Placement{MachineID: "dev-box"},
	}, nil
}

func (h *proposalTestHub) DeviceCall(_ context.Context, call w.DeviceCall) (json.RawMessage, error) {
	switch call.Method {
	case w.DeviceDevicesList:
		return json.RawMessage(`{"devices":[{"id":"dev-box","name":"Dev Box","online":true,"home":"/home/dev","home_real":"/home/dev","assistant_workspace":"/home/dev/.persona/assistant","launchers":[{"name":"codex","agent":"codex","models":["gpt-5.4"]}]}]}`), nil
	case w.DeviceSessionsList:
		h.mu.Lock()
		list := append([]proto.Session(nil), h.sessions...)
		h.mu.Unlock()
		raw, _ := json.Marshal(struct {
			Sessions []proto.Session `json:"sessions"`
		}{Sessions: list})
		return raw, nil
	case w.DeviceSessionGet:
		var p struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(call.Params, &p)
		h.mu.Lock()
		var found proto.Session
		ok := false
		for _, s := range h.sessions {
			if s.SessionID == p.SessionID {
				found, ok = s, true
				break
			}
		}
		h.mu.Unlock()
		raw, _ := json.Marshal(struct {
			Session proto.Session `json:"session"`
			OK      bool          `json:"ok"`
		}{Session: found, OK: ok})
		return raw, nil
	case w.DeviceSessionStart:
		h.mu.Lock()
		h.startedCalls++
		h.mu.Unlock()
		return json.RawMessage(`{"session_id":"sess_started_1","agent":"codex"}`), nil
	case "workspace.resolve":
		var in struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal(call.Params, &in)
		return json.Marshal(proto.Workspace{ID: in.Path, Cwd: in.Path, Available: true})
	case "worktree.status":
		return json.RawMessage(`{"path":"/work/repo","worktree":false}`), nil
	default:
		return json.RawMessage(`{}`), nil
	}
}

func (h *proposalTestHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (h *proposalTestHub) AppCall(context.Context, w.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (h *proposalTestHub) NotifyRequest(context.Context, w.NotifyRequest) (w.NotifyResult, error) {
	return w.NotifyResult{}, nil
}
func (h *proposalTestHub) Snapshot(context.Context, w.Snapshot) (w.SnapshotResult, error) {
	return w.SnapshotResult{}, nil
}
func (h *proposalTestHub) Broadcast(_ context.Context, b w.Broadcast) {
	h.mu.Lock()
	h.broadcasts = append(h.broadcasts, b)
	h.mu.Unlock()
}
func (h *proposalTestHub) InboxChanged(context.Context, w.InboxChanged) {}
func (h *proposalTestHub) Tell(string, any) error                       { return nil }

func (h *proposalTestHub) startCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.startedCalls
}

func (h *proposalTestHub) hasPlanBroadcast(planID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, b := range h.broadcasts {
		if strings.Contains(string(b.Message), planID) {
			return true
		}
	}
	return false
}

func newTestService(t *testing.T) (*assistant.Service, *proposalTestHub) {
	t.Helper()
	hub := newProposalTestHub()
	svc := assistant.New(assistant.Options{Hub: hub, Modules: []modapi.Module{}})
	if wRes, body := doHTTP(t, svc, http.MethodPut, "/api/v1/assistant",
		`{"machine_id":"dev-box","main":"conv_main"}`, "full", ""); wRes.Code != http.StatusOK {
		t.Fatalf("seed assistant main: %d %v", wRes.Code, body)
	}
	return svc, hub
}

func doHTTP(t *testing.T, svc http.Handler, method, path, body, role, extID string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if role != "" {
		req.Header.Set(w.RoleHeader, role)
	}
	if extID != "" {
		req.Header.Set(w.ExtensionHeader, extID)
	}
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func createTodo(t *testing.T, svc http.Handler, title, notes string) string {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"title": title, "notes": notes})
	rec, out := doHTTP(t, svc, http.MethodPost, "/api/v1/todos", string(payload), "full", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("create todo: %d %v", rec.Code, out)
	}
	todo := out["todo"].(map[string]any)
	return todo["id"].(string)
}

func TestExtensionTaskPlanProposalEndToEndFailClosed(t *testing.T) {
	svc, hub := newTestService(t)
	todoID := createTodo(t, svc, "Ship scoped plan proposal", "Implement fail-closed extension proposal slice")

	// 1. Submit valid proposal as extension with idempotency_key.
	propBody := `{"idempotency_key":"prop-001","machine":"dev-box","cwd":"/work/repo","launcher":"codex","done_when":["unit tests pass"],"work_mode":"execute","completion_mode":"inherit"}`
	rec, res := doHTTP(t, svc, http.MethodPost, "/api/v1/todos/"+todoID+"/plans", propBody, "extension", "workbench-ext")
	if rec.Code != http.StatusOK {
		t.Fatalf("propose plan: %d %v", rec.Code, res)
	}
	plan := res["plan"].(map[string]any)
	planID := plan["id"].(string)
	if plan["state"] != "open" {
		t.Fatalf("plan state = %v, want open (fail-closed default)", plan["state"])
	}
	if plan["origin"] != "extension:workbench-ext" {
		t.Fatalf("plan origin = %v, want extension:workbench-ext", plan["origin"])
	}
	if plan["conversation"] != "conv_main" {
		t.Fatalf("plan conversation = %v, want conv_main", plan["conversation"])
	}
	tasks := plan["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("want 1 task, got %d", len(tasks))
	}
	task := tasks[0].(map[string]any)
	if task["reuse_todo"] != todoID || task["role"] != "worker" || task["origin"] != "extension:workbench-ext" {
		t.Fatalf("unexpected task metadata: %v", task)
	}
	if task["user_requested"] == true || task["owner_started"] == true {
		t.Fatalf("hub-owned flags must stay false: %v", task)
	}
	if task["resolved"] == nil {
		t.Fatalf("expected launch.Resolve snapshot on resolved task, got nil")
	}
	brief := task["brief"].(map[string]any)
	if brief["started_by"] != "extension:workbench-ext" || brief["trigger"] != "extension" {
		t.Fatalf("unexpected brief provenance: %v", brief)
	}
	if brief["work_mode_now"] != "execute" || brief["completion_mode_now"] != "inherit" {
		t.Fatalf("unexpected brief contract: %v", brief)
	}
	// Fail-closed: zero Agents started even under orchestration_policy=autonomous.
	if hub.startCount() != 0 {
		t.Fatalf("extension proposal silently started %d agent(s)", hub.startCount())
	}
	if !hub.hasPlanBroadcast(planID) {
		t.Fatalf("expected TaskPlanChanged broadcast for %s", planID)
	}

	// Supervising conversation feed shows the open Start plan card.
	feedRec, feedBody := doHTTP(t, svc, http.MethodGet, "/api/v1/assistant/conversations/conv_main/feed", "", "full", "")
	if feedRec.Code != http.StatusOK {
		t.Fatalf("feed read: %d %v", feedRec.Code, feedBody)
	}
	if !strings.Contains(feedRec.Body.String(), planID) {
		t.Fatalf("supervising conversation feed missing plan card %s", planID)
	}

	// 2. Idempotency replay returns existing plan without creating duplicate plans or starts.
	rec2, res2 := doHTTP(t, svc, http.MethodPost, "/api/v1/todos/"+todoID+"/plans", propBody, "extension", "workbench-ext")
	if rec2.Code != http.StatusOK || res2["replayed"] != true || res2["plan"].(map[string]any)["id"] != planID {
		t.Fatalf("idempotency replay failed: %d %v", rec2.Code, res2)
	}
	if hub.startCount() != 0 {
		t.Fatalf("replay started agent(s): %d", hub.startCount())
	}

	// 3. Replaying same key with different payload fails closed with 409 idempotency_conflict.
	conflictBody := `{"idempotency_key":"prop-001","prompt":"Mutated prompt","machine":"dev-box","cwd":"/work/repo","launcher":"codex"}`
	rec3, res3 := doHTTP(t, svc, http.MethodPost, "/api/v1/todos/"+todoID+"/plans", conflictBody, "extension", "workbench-ext")
	if rec3.Code != http.StatusConflict || res3["code"] != "idempotency_conflict" {
		t.Fatalf("conflict check: got %d %v, want 409 idempotency_conflict", rec3.Code, res3)
	}

	// 4. Cross-extension isolation on GET and idempotency key namespace.
	if getOwn, body := doHTTP(t, svc, http.MethodGet, "/api/v1/todos/"+todoID+"/plans/"+planID, "", "extension", "workbench-ext"); getOwn.Code != http.StatusOK || body["plan"].(map[string]any)["id"] != planID {
		t.Fatalf("owning extension GET failed: %d %v", getOwn.Code, body)
	}
	if getOther, body := doHTTP(t, svc, http.MethodGet, "/api/v1/todos/"+todoID+"/plans/"+planID, "", "extension", "other-ext"); getOther.Code != http.StatusNotFound {
		t.Fatalf("other extension GET must 404, got %d %v", getOther.Code, body)
	}
	recOther, resOther := doHTTP(t, svc, http.MethodPost, "/api/v1/todos/"+todoID+"/plans", propBody, "extension", "other-ext")
	if recOther.Code != http.StatusOK || resOther["plan"].(map[string]any)["id"] == planID {
		t.Fatalf("other extension must get isolated plan ID, got %d %v", recOther.Code, resOther)
	}

	// 5. Extension cannot start or dismiss the plan; only the owner can tap Start.
	if extStart, body := doHTTP(t, svc, http.MethodPost, "/api/v1/task-plans/"+planID+"/start", `{}`, "extension", "workbench-ext"); extStart.Code != http.StatusForbidden {
		t.Fatalf("extension start must 403, got %d %v", extStart.Code, body)
	}
	if extDismiss, body := doHTTP(t, svc, http.MethodPost, "/api/v1/task-plans/"+planID+"/dismiss", `{}`, "extension", "workbench-ext"); extDismiss.Code != http.StatusForbidden {
		t.Fatalf("extension dismiss must 403, got %d %v", extDismiss.Code, body)
	}
	ownerStart, ownerStartBody := doHTTP(t, svc, http.MethodPost, "/api/v1/task-plans/"+planID+"/start", `{}`, "full", "")
	if ownerStart.Code != http.StatusOK {
		t.Fatalf("owner start on proposed plan failed: %d %v", ownerStart.Code, ownerStartBody)
	}
	if ownerStartBody["plan"].(map[string]any)["state"] != "started" {
		t.Fatalf("owner start state = %v, want started", ownerStartBody["plan"].(map[string]any)["state"])
	}
}

func TestExtensionProposalRefusesIneligibleTodosAndValidationErrors(t *testing.T) {
	svc, hub := newTestService(t)

	// Non-existent todo -> 404.
	if rec, body := doHTTP(t, svc, http.MethodPost, "/api/v1/todos/todo_missing/plans",
		`{"idempotency_key":"k1","machine":"dev-box","cwd":"/work/repo"}`, "extension", "ext-a"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing todo: got %d %v, want 404", rec.Code, body)
	}

	// Closed (done) todo -> 409 todo_not_eligible.
	doneID := createTodo(t, svc, "Already done", "")
	if rec, body := doHTTP(t, svc, http.MethodPatch, "/api/v1/todos/"+doneID, `{"done":true}`, "full", ""); rec.Code != http.StatusOK {
		t.Fatalf("mark todo done: %d %v", rec.Code, body)
	}
	if rec, body := doHTTP(t, svc, http.MethodPost, "/api/v1/todos/"+doneID+"/plans",
		`{"idempotency_key":"k1","machine":"dev-box","cwd":"/work/repo"}`, "extension", "ext-a"); rec.Code != http.StatusConflict || body["code"] != "todo_not_eligible" {
		t.Fatalf("done todo: got %d %v, want 409 todo_not_eligible", rec.Code, body)
	}

	// Active-occupied todo -> 409 todo_not_eligible.
	busyID := createTodo(t, svc, "Busy task", "")
	hub.mu.Lock()
	hub.sessions = append(hub.sessions, proto.Session{MachineID: "dev-box", SessionID: "sess_live", Title: "Worker", Cwd: "/work/repo"})
	hub.mu.Unlock()
	if rec, body := doHTTP(t, svc, http.MethodPut, "/api/v1/todos/"+busyID+"/agents/dev-box/sess_live", `{}`, "full", ""); rec.Code != http.StatusOK {
		t.Fatalf("link live agent: %d %v", rec.Code, body)
	}
	if rec, body := doHTTP(t, svc, http.MethodPost, "/api/v1/todos/"+busyID+"/plans",
		`{"idempotency_key":"k1","machine":"dev-box","cwd":"/work/repo"}`, "extension", "ext-a"); rec.Code != http.StatusConflict || body["code"] != "todo_not_eligible" {
		t.Fatalf("busy todo: got %d %v, want 409 todo_not_eligible", rec.Code, body)
	}

	// Launch / workspace validation errors refuse before persisting any plan.
	openID := createTodo(t, svc, "Open task", "")
	for name, payload := range map[string]string{
		"unknown_machine":     `{"idempotency_key":"bad1","machine":"ghost-box","cwd":"/work/repo"}`,
		"assistant_workspace": `{"idempotency_key":"bad2","machine":"dev-box","cwd":"/home/dev/.persona/assistant"}`,
		"invalid_model_id":    `{"idempotency_key":"bad3","machine":"dev-box","cwd":"/work/repo","model":"bad model id"}`,
		"missing_cwd":         `{"idempotency_key":"bad4","machine":"dev-box"}`,
		"below_delivery_gate": `{"idempotency_key":"bad5","machine":"dev-box","cwd":"/work/repo","completion_mode":"draft"}`,
		"auto_machine_policy": `{"idempotency_key":"policy-auto","cwd":"/work/repo","machine_policy":"auto"}`,
	} {
		t.Run(name, func(t *testing.T) {
			rec, body := doHTTP(t, svc, http.MethodPost, "/api/v1/todos/"+openID+"/plans", payload, "extension", "ext-a")
			if rec.Code != http.StatusBadRequest || body["code"] != "invalid_input" {
				t.Fatalf("%s: got %d %v, want 400 invalid_input", name, rec.Code, body)
			}
		})
	}

	// Explicit machine="auto" normalizes to empty machine for automatic placement.
	autoRec, autoBody := doHTTP(t, svc, http.MethodPost, "/api/v1/todos/"+openID+"/plans",
		`{"idempotency_key":"auto1","machine":"auto","cwd":"/work/repo"}`, "extension", "ext-a")
	if autoRec.Code != http.StatusOK {
		t.Fatalf("machine=auto proposal failed: %d %v", autoRec.Code, autoBody)
	}
	autoTasks := autoBody["plan"].(map[string]any)["tasks"].([]any)
	if got := autoTasks[0].(map[string]any)["machine"]; got != "" {
		t.Fatalf("machine=auto task machine = %q, want empty", got)
	}
}

func TestExtensionProposalEnforcesDispatchGuardAndPolicy(t *testing.T) {
	svc, _ := newTestService(t)
	todoID := createTodo(t, svc, "Guarded task", "Check dispatch guards")

	// 1. dispatch_guard denying task_plan on supervising conversation blocks proposals fail-closed.
	expires := time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339)
	guardBody := `{"dispatch_guard":{"enabled":true,"expires_at":"` + expires + `","targets":[{"machine_id":"dev-box","session_id":"conv_main","deny":["task_plan"]}]}}`
	if rec, body := doHTTP(t, svc, http.MethodPut, "/api/v1/assistant/dispatch-guard", guardBody, "full", ""); rec.Code != http.StatusOK {
		t.Fatalf("set dispatch guard: %d %v", rec.Code, body)
	}
	if rec, body := doHTTP(t, svc, http.MethodPost, "/api/v1/todos/"+todoID+"/plans",
		`{"idempotency_key":"g1","machine":"dev-box","cwd":"/work/repo"}`, "extension", "ext-a"); rec.Code != http.StatusForbidden || body["code"] != "dispatch_refused" {
		t.Fatalf("dispatch_guard: got %d %v, want 403 dispatch_refused", rec.Code, body)
	}
	// Clear dispatch guard.
	if rec, body := doHTTP(t, svc, http.MethodPut, "/api/v1/assistant/dispatch-guard", `{"dispatch_guard":{"enabled":false,"targets":[]}}`, "full", ""); rec.Code != http.StatusOK {
		t.Fatalf("clear dispatch guard: %d %v", rec.Code, body)
	}

	// 2. dispatch_policy denying task_plan on main blocks proposals fail-closed.
	policyBody := `{"dispatch_policy":{"rules":[{"conversation_class":"main","deny":["task_plan"],"message":"main dispatch paused"}]}}`
	if rec, body := doHTTP(t, svc, http.MethodPut, "/api/v1/assistant/dispatch-policy", policyBody, "full", ""); rec.Code != http.StatusOK {
		t.Fatalf("set dispatch policy: %d %v", rec.Code, body)
	}
	if rec, body := doHTTP(t, svc, http.MethodPost, "/api/v1/todos/"+todoID+"/plans",
		`{"idempotency_key":"p1","machine":"dev-box","cwd":"/work/repo"}`, "extension", "ext-a"); rec.Code != http.StatusForbidden || body["code"] != "dispatch_refused" {
		t.Fatalf("dispatch_policy: got %d %v, want 403 dispatch_refused", rec.Code, body)
	}
}

func TestExtensionProposalRefusesHiddenProtectedSpace(t *testing.T) {
	svc, hub := newTestService(t)

	// Mark a session/conversation as living in the protected Health space (hidden from extensions).
	healthDir := identity.HealthDir("/home/dev")
	hub.mu.Lock()
	hub.sessions = append(hub.sessions, proto.Session{
		MachineID: "dev-box",
		SessionID: "conv_health",
		Assistant: true,
		Title:     "Health",
		Cwd:       healthDir,
	})
	hub.mu.Unlock()

	// Create a to-do anchored in the Health space directory.
	healthTodo := createTodo(t, svc, "Private health note", "")
	if rec, body := doHTTP(t, svc, http.MethodPut, "/api/v1/todos/"+healthTodo+"/agents/dev-box/conv_health", `{}`, "full", ""); rec.Code != http.StatusOK {
		t.Fatalf("anchor health todo failed: %d %v", rec.Code, body)
	}

	// Extension proposal against a Health-space to-do must fail closed with 404 (never leak or create a plan).
	rec, body := doHTTP(t, svc, http.MethodPost, "/api/v1/todos/"+healthTodo+"/plans",
		`{"idempotency_key":"h1","machine":"dev-box","cwd":"/work/repo"}`, "extension", "ext-a")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("health-space todo proposal: got %d %v, want 404 fail-closed", rec.Code, body)
	}
}
