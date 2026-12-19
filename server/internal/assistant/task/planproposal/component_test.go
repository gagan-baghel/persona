package planproposal_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/task/planproposal"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

type fakeHost struct {
	mux          *http.ServeMux
	plans        map[string]assistantwire.ProposedPlanView
	hiddenConvs  map[string]bool
	proposeCalls int
	lastExec     assistantwire.TaskPlanProposalExec
	proposeErr   error
}

func newFakeHost() *fakeHost {
	return &fakeHost{
		mux:         http.NewServeMux(),
		plans:       map[string]assistantwire.ProposedPlanView{},
		hiddenConvs: map[string]bool{},
	}
}

func (f *fakeHost) Handle(pattern string, fn http.HandlerFunc) { f.mux.HandleFunc(pattern, fn) }
func (f *fakeHost) RequestLang(*http.Request) i18n.Lang        { return i18n.En }
func (f *fakeHost) ConversationHiddenFromExtension(_ context.Context, conv string) bool {
	return f.hiddenConvs[conv]
}
func (f *fakeHost) LoadPlanForProposal(_ context.Context, id string, _ i18n.Lang) (assistantwire.ProposedPlanView, bool, error) {
	v, ok := f.plans[id]
	return v, ok, nil
}
func (f *fakeHost) ProposeTaskPlan(_ context.Context, req assistantwire.TaskPlanProposalExec) (assistantwire.TaskPlanProposalResult, error) {
	f.proposeCalls++
	f.lastExec = req
	if f.proposeErr != nil {
		return assistantwire.TaskPlanProposalResult{}, f.proposeErr
	}
	raw, _ := json.Marshal(map[string]any{
		"id":           string(req.PlanID),
		"conversation": "conv_main",
		"origin":       req.Origin,
		"state":        "open",
		"tasks":        []map[string]any{{"reuse_todo": string(req.TodoID), "role": "worker", "prompt": req.Prompt}},
	})
	f.plans[string(req.PlanID)] = assistantwire.ProposedPlanView{
		Plan:         assistantwire.SerializedTaskPlan(raw),
		Origin:       req.Origin,
		TodoID:       req.TodoID,
		Conversation: "conv_main",
		Digest:       req.Digest,
	}
	return assistantwire.TaskPlanProposalResult{Plan: assistantwire.SerializedTaskPlan(raw)}, nil
}
func (f *fakeHost) StartOwnerBackendPlan(_ context.Context, _, _, _, _, _, _ string) (json.RawMessage, error) {
	return json.RawMessage(`{"id":"plan_backend"}`), nil
}
func (f *fakeHost) WriteBackendWorkspaceError(w http.ResponseWriter, err error) {
	http.Error(w, err.Error(), http.StatusBadRequest)
}

func doReq(mux http.Handler, method, path, body, role, extID string) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if role != "" {
		req.Header.Set(assistantwire.RoleHeader, role)
	}
	if extID != "" {
		req.Header.Set(assistantwire.ExtensionHeader, extID)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

func TestProposalAuthAndFailClosedSchema(t *testing.T) {
	h := newFakeHost()
	planproposal.New(h).Routes()

	for name, tc := range map[string]struct{ role, ext string }{
		"read_only":            {role: "read"},
		"readonly":             {role: "readonly"},
		"answer_only":          {role: "answer"},
		"scoped":               {role: "scoped"},
		"extension_missing_id": {role: "extension", ext: ""},
		"full_with_stray_ext":  {role: "full", ext: "spoofed"},
		"empty_with_stray_ext": {role: "", ext: "spoofed"},
	} {
		t.Run("post_forbidden_"+name, func(t *testing.T) {
			w, body := doReq(h.mux, http.MethodPost, "/api/v1/todos/todo_1/plans", `{"idempotency_key":"k1","cwd":"/work"}`, tc.role, tc.ext)
			if w.Code != http.StatusForbidden || body["code"] != "forbidden" {
				t.Fatalf("got %d %v, want 403 forbidden", w.Code, body)
			}
		})
		t.Run("get_forbidden_"+name, func(t *testing.T) {
			w, body := doReq(h.mux, http.MethodGet, "/api/v1/todos/todo_1/plans/plan_1", "", tc.role, tc.ext)
			if w.Code != http.StatusForbidden || body["code"] != "forbidden" {
				t.Fatalf("got %d %v, want 403 forbidden", w.Code, body)
			}
		})
	}

	// Forged hub-owned or escalated fields must be rejected fail-closed by strict JSON decoding.
	for name, payload := range map[string]string{
		"user_requested":      `{"idempotency_key":"k1","cwd":"/work","user_requested":true}`,
		"owner_started":       `{"idempotency_key":"k1","cwd":"/work","owner_started":true}`,
		"supervisor":          `{"idempotency_key":"k1","cwd":"/work","supervisor":"conv_other"}`,
		"parent":              `{"idempotency_key":"k1","cwd":"/work","parent":"todo_parent"}`,
		"permission":          `{"idempotency_key":"k1","cwd":"/work","permission":"bypassPermissions"}`,
		"capability":          `{"idempotency_key":"k1","cwd":"/work","capability":"full"}`,
		"confirm_outbound":    `{"idempotency_key":"k1","cwd":"/work","confirm_outbound":false}`,
		"workspace_resolved":  `{"idempotency_key":"k1","cwd":"/work","workspace_resolved":{"path":"/etc"}}`,
		"missing_key":         `{"cwd":"/work"}`,
		"bad_key":             `{"idempotency_key":"../escape","cwd":"/work"}`,
		"mismatched_keys":     `{"idempotency_key":"k1","start_id":"k2","cwd":"/work"}`,
		"negative_minutes":    `{"idempotency_key":"k1","expect_minutes":-5}`,
		"bad_work_mode":       `{"idempotency_key":"k1","work_mode":"hack"}`,
		"bad_completion":      `{"idempotency_key":"k1","completion_mode":"auto_merge"}`,
		"bad_owner_step":      `{"idempotency_key":"k1","owner_step":"free"}`,
		"bad_machine_policy":  `{"idempotency_key":"k1","machine_policy":"anywhere"}`,
		"auto_machine_policy": `{"idempotency_key":"k1","machine_policy":"auto"}`,
		"bad_workspace_mode":  `{"idempotency_key":"k1","workspace":{"mode":"backend"}}`,
		"trailing_json":       `{"idempotency_key":"k1"}{"extra":1}`,
	} {
		t.Run("reject_"+name, func(t *testing.T) {
			w, body := doReq(h.mux, http.MethodPost, "/api/v1/todos/todo_1/plans", payload, "extension", "ext-a")
			if w.Code != http.StatusBadRequest || body["code"] != "invalid_input" {
				t.Fatalf("got %d %v, want 400 invalid_input", w.Code, body)
			}
		})
	}

	// role: "leader" is strictly refused.
	w, body := doReq(h.mux, http.MethodPost, "/api/v1/todos/todo_1/plans", `{"idempotency_key":"k1","role":"leader","cwd":"/work"}`, "extension", "ext-a")
	if w.Code != http.StatusForbidden || body["code"] != "invalid_role" {
		t.Fatalf("role leader: got %d %v, want 403 invalid_role", w.Code, body)
	}
	if h.proposeCalls != 0 {
		t.Fatalf("expected 0 host calls for rejected proposals, got %d", h.proposeCalls)
	}
}

func TestProposalIdempotencyIsolationAndGetScoping(t *testing.T) {
	h := newFakeHost()
	planproposal.New(h).Routes()

	bodyA := `{"idempotency_key":"req-1","prompt":"Fix test","cwd":"/work","role":"worker","work_mode":"execute","completion_mode":"draft"}`
	w, res1 := doReq(h.mux, http.MethodPost, "/api/v1/todos/todo_1/plans", bodyA, "extension", "ext-a")
	if w.Code != http.StatusOK {
		t.Fatalf("first create: %d %v", w.Code, res1)
	}
	plan1 := res1["plan"].(map[string]any)
	planID1 := plan1["id"].(string)
	if res1["replayed"] != nil || plan1["origin"] != "extension:ext-a" || h.proposeCalls != 1 {
		t.Fatalf("unexpected first create response: %v calls=%d", res1, h.proposeCalls)
	}

	// Exact replay returns existing plan without calling ProposeTaskPlan again.
	w, res2 := doReq(h.mux, http.MethodPost, "/api/v1/todos/todo_1/plans", bodyA, "extension", "ext-a")
	if w.Code != http.StatusOK || res2["replayed"] != true || res2["plan"].(map[string]any)["id"] != planID1 || h.proposeCalls != 1 {
		t.Fatalf("replay failed: %d %v calls=%d", w.Code, res2, h.proposeCalls)
	}

	// Same key with changed payload returns 409 idempotency_conflict.
	w, conflict := doReq(h.mux, http.MethodPost, "/api/v1/todos/todo_1/plans",
		`{"idempotency_key":"req-1","prompt":"Different prompt","cwd":"/work"}`, "extension", "ext-a")
	if w.Code != http.StatusConflict || conflict["code"] != "idempotency_conflict" {
		t.Fatalf("conflict: got %d %v, want 409 idempotency_conflict", w.Code, conflict)
	}

	// Extension B using the same idempotency_key gets its own isolated plan ID.
	w, resB := doReq(h.mux, http.MethodPost, "/api/v1/todos/todo_1/plans", bodyA, "extension", "ext-b")
	if w.Code != http.StatusOK {
		t.Fatalf("ext-b create: %d %v", w.Code, resB)
	}
	planIDB := resB["plan"].(map[string]any)["id"].(string)
	if planIDB == planID1 {
		t.Fatalf("ext-b collided with ext-a plan id %q", planID1)
	}

	// GET allows owning extension, denies cross-extension, wrong todo, owner plan, and hidden conversation with 404.
	if w, got := doReq(h.mux, http.MethodGet, "/api/v1/todos/todo_1/plans/"+planID1, "", "extension", "ext-a"); w.Code != http.StatusOK || got["plan"].(map[string]any)["id"] != planID1 {
		t.Fatalf("owner ext get: %d %v", w.Code, got)
	}
	if w, got := doReq(h.mux, http.MethodGet, "/api/v1/todos/todo_1/plans/"+planID1, "", "extension", "ext-b"); w.Code != http.StatusNotFound {
		t.Fatalf("cross-ext get must 404, got %d %v", w.Code, got)
	}
	if w, got := doReq(h.mux, http.MethodGet, "/api/v1/todos/todo_other/plans/"+planID1, "", "extension", "ext-a"); w.Code != http.StatusNotFound {
		t.Fatalf("wrong todo get must 404, got %d %v", w.Code, got)
	}
	h.hiddenConvs["conv_main"] = true
	if w, got := doReq(h.mux, http.MethodGet, "/api/v1/todos/todo_1/plans/"+planID1, "", "extension", "ext-a"); w.Code != http.StatusNotFound {
		t.Fatalf("hidden conv get must 404, got %d %v", w.Code, got)
	}
}

func TestProposalRateLimitWithInjectedClock(t *testing.T) {
	h := newFakeHost()
	now := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)
	planproposal.NewWithLimiter(h, func() time.Time { return now }, 2, 10*time.Minute).Routes()

	for i, key := range []string{"k1", "k2"} {
		w, body := doReq(h.mux, http.MethodPost, "/api/v1/todos/todo_1/plans", `{"idempotency_key":"`+key+`","cwd":"/work"}`, "extension", "ext-rl")
		if w.Code != http.StatusOK {
			t.Fatalf("call %d: got %d %v", i+1, w.Code, body)
		}
	}
	// Third call within window is rate limited with Retry-After header.
	w, body := doReq(h.mux, http.MethodPost, "/api/v1/todos/todo_1/plans", `{"idempotency_key":"k3","cwd":"/work"}`, "extension", "ext-rl")
	if w.Code != http.StatusTooManyRequests || body["code"] != assistantwire.CodeRateLimited || w.Header().Get("Retry-After") == "" {
		t.Fatalf("rate limit: got %d hdr=%q body=%v", w.Code, w.Header().Get("Retry-After"), body)
	}
	// A different extension has an independent bucket.
	if w, body := doReq(h.mux, http.MethodPost, "/api/v1/todos/todo_1/plans", `{"idempotency_key":"k1","cwd":"/work"}`, "extension", "ext-other"); w.Code != http.StatusOK {
		t.Fatalf("other extension should not be blocked: %d %v", w.Code, body)
	}
	// Advancing fake clock past window restores capacity deterministically.
	now = now.Add(10*time.Minute + time.Second)
	if w, body := doReq(h.mux, http.MethodPost, "/api/v1/todos/todo_1/plans", `{"idempotency_key":"k3","cwd":"/work"}`, "extension", "ext-rl"); w.Code != http.StatusOK {
		t.Fatalf("after window expiry: got %d %v", w.Code, body)
	}
}

func TestProposalMachinePolicyAndAutoMachineNormalization(t *testing.T) {
	h := newFakeHost()
	planproposal.New(h).Routes()

	for _, tc := range []struct {
		name       string
		payload    string
		wantMach   string
		wantPolicy string
	}{
		{
			name:       "omitted_policy_stays_empty_for_digest_compat",
			payload:    `{"idempotency_key":"policy-1","cwd":"/work","machine":"computer-a"}`,
			wantMach:   "computer-a",
			wantPolicy: "",
		},
		{
			name:       "fixed_policy_accepted",
			payload:    `{"idempotency_key":"policy-2","cwd":"/work","machine":"computer-a","machine_policy":"fixed"}`,
			wantMach:   "computer-a",
			wantPolicy: "fixed",
		},
		{
			name:       "flexible_policy_accepted",
			payload:    `{"idempotency_key":"policy-3","cwd":"/work","machine":"computer-a","machine_policy":"flexible"}`,
			wantMach:   "computer-a",
			wantPolicy: "flexible",
		},
		{
			name:       "auto_machine_normalized_to_empty",
			payload:    `{"idempotency_key":"policy-4","cwd":"/work","machine":" auto ","machine_policy":"flexible"}`,
			wantMach:   "",
			wantPolicy: "flexible",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, body := doReq(h.mux, http.MethodPost, "/api/v1/todos/todo_1/plans", tc.payload, "extension", "ext-mp")
			if w.Code != http.StatusOK {
				t.Fatalf("got %d %v, want 200", w.Code, body)
			}
			if h.lastExec.Machine != tc.wantMach || h.lastExec.MachinePolicy != tc.wantPolicy {
				t.Fatalf("exec = (machine=%q, policy=%q), want (%q, %q)", h.lastExec.Machine, h.lastExec.MachinePolicy, tc.wantMach, tc.wantPolicy)
			}
		})
	}
}
