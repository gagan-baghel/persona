package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

type readonlyFollowupHub struct {
	*cleanupTestHub
	itemsMu    sync.Mutex
	items      map[string][]proto.Item
	beforeStop func()
}

func newReadonlyFollowupService(t *testing.T) (*assistant.Service, *readonlyFollowupHub) {
	t.Helper()
	return newReadonlyFollowupServiceStore(t, nil)
}

func newReadonlyFollowupServiceStore(t *testing.T, store assistant.Store) (*assistant.Service, *readonlyFollowupHub) {
	t.Helper()
	h := &readonlyFollowupHub{
		cleanupTestHub: &cleanupTestHub{workspaceStartHub: newWorkspaceStartHub("/example/home", "/code/app")},
		items:          map[string][]proto.Item{"conv1": {{Role: "user", Kind: proto.KindText, Text: "Proceed"}}},
	}
	h.setSessions("server",
		proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/server/.persona/assistant"},
	)
	opts := assistant.Options{
		Hub:     h,
		Devices: &legacyFindingsDevices{Devices: devices.New(devices.Options{}), hub: h},
		Logf:    func(string, ...any) {},
	}
	if store != nil {
		opts.Store = func() assistant.Store { return store }
	}
	s := assistant.New(opts)
	requireCleanupHTTP(t, s, http.MethodPut, "/api/v1/assistant", map[string]string{"machine_id": "server", "main": "conv1"})
	return s, h
}

func (h *readonlyFollowupHub) setConvItems(sessionID string, items ...proto.Item) {
	h.itemsMu.Lock()
	h.items[sessionID] = append([]proto.Item(nil), items...)
	h.itemsMu.Unlock()
}

func (h *readonlyFollowupHub) DeviceCall(ctx context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	if p.Method == "session.stop" && h.beforeStop != nil {
		h.beforeStop()
	}
	if p.Method == assistantwire.DeviceSessionItems {
		var in struct {
			SessionID string `json:"session_id"`
		}
		b, _ := json.Marshal(p.Params)
		_ = json.Unmarshal(b, &in)
		h.itemsMu.Lock()
		items := append([]proto.Item(nil), h.items[in.SessionID]...)
		h.itemsMu.Unlock()
		return json.Marshal(map[string]any{"items": items})
	}
	return h.cleanupTestHub.DeviceCall(ctx, p)
}

// startReadonlyAudit dispatches a read-only audit to-do, marks its Agent done/reusable, and optionally closes the to-do.
func startReadonlyAudit(t *testing.T, s *assistant.Service, h *readonlyFollowupHub, title string, closeTodo bool) (todoID string, sessionID string) {
	t.Helper()
	startsBefore := h.cleanupStarts()
	out, err := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
		"title":      title,
		"goal":       "Audit the target without modifying files",
		"role":       "worker",
		"machine":    "box",
		"cwd":        "/code/app",
		"workspace":  "none",
		"why":        "box has the repository",
		"prompt":     "Inspect the repository read-only and summarize findings.",
		"done_when":  []string{"Audit summary reported"},
		"readonly":   true,
		"capability": "readonly",
	}}})
	if err != nil {
		t.Fatalf("readonly audit task_plan failed: %v (%s)", err, out)
	}
	waitWorkspaceCond(t, "readonly audit Agent to start and link", func() bool {
		if h.cleanupStarts() <= startsBefore {
			return false
		}
		code, body := resumeHTTPJSON(t, s, http.MethodGet, "/api/v1/todos", nil)
		if code != http.StatusOK {
			return false
		}
		var resp struct {
			Todos []struct {
				ID     string `json:"id"`
				Title  string `json:"title"`
				Agents []struct {
					SessionID string `json:"session_id"`
				} `json:"agents"`
			} `json:"todos"`
		}
		if json.Unmarshal(body, &resp) != nil {
			return false
		}
		for _, td := range resp.Todos {
			if td.Title == title && len(td.Agents) == 1 && td.Agents[0].SessionID != "" {
				todoID = td.ID
				sessionID = td.Agents[0].SessionID
				return true
			}
		}
		return false
	})

	// Mark the audit Agent completed & reusable (within dispatchRecentClose).
	h.resumeFakeHub.mu.Lock()
	for i := range h.resumeFakeHub.sessions["box"] {
		if h.resumeFakeHub.sessions["box"][i].SessionID == sessionID {
			h.resumeFakeHub.sessions["box"][i].Status = proto.StatusDone
			h.resumeFakeHub.sessions["box"][i].State = proto.StateIdle
			h.resumeFakeHub.sessions["box"][i].Capabilities = &proto.SessionCapabilities{
				Read: true, Send: true, StopCause: proto.StopTaskCompleted,
			}
		}
	}
	h.resumeFakeHub.mu.Unlock()

	if closeTodo {
		if rep := callAgentTool(t, s, "box", sessionID, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"Audit clean.","findings":[]}`)); rep.IsError {
			t.Fatalf("readonly audit clean report failed: %+v", rep)
		}
		requireCleanupHTTP(t, s, http.MethodPatch, "/api/v1/todos/"+todoID, map[string]any{"done": true})
	}
	return todoID, sessionID
}

func TestClosedReadonlyAuditFollowupStartAndRefusals(t *testing.T) {
	const auditTitle = "Audit sample cache"

	t.Run("owner Start succeeds directly for closed read-only audit with distinct_from (same title)", func(t *testing.T) {
		s, h := newReadonlyFollowupService(t)
		auditID, _ := startReadonlyAudit(t, s, h, auditTitle, true)

		out, err := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title":         auditTitle,
			"goal":          "Implement the owner-approved cache cleanup",
			"role":          "worker",
			"machine":       "box",
			"cwd":           "/code/app",
			"workspace":     "none",
			"permission":    "bypassPermissions",
			"readonly":      false,
			"owner_step":    "irreversible",
			"why":           "box has the repository",
			"prompt":        inventoryCleanupPrompt,
			"done_when":     []string{"Only cache-a and cache-b removed"},
			"out_of_bounds": []string{"Leave all other entries untouched"},
			"distinct_from": []map[string]string{{
				"todo_id": auditID,
				"reason":  "Closed read-only audit; separate owner-approved writable implementation",
			}},
		}}})
		planID := cleanupPlanID.FindString(out)
		if err != nil || planID == "" {
			t.Fatalf("Start-gated follow-up task_plan failed: err=%v out=%s", err, out)
		}

		// Owner taps Start on iOS/Web/Desktop with an empty body (no allow_overlap_indices).
		code, body := resumeHTTPJSON(t, s, http.MethodPost, taskPlansPath+planID+"/start", map[string]any{})
		if code != http.StatusOK {
			t.Fatalf("owner Start on closed read-only follow-up returned %d, want 200; body=%s", code, body)
		}
		var resp struct {
			Plan assistant.TaskPlan `json:"plan"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("decode start response: %v", err)
		}
		if resp.Plan.State != "started" || len(resp.Plan.Tasks) != 1 || resp.Plan.Tasks[0].TodoID == "" || resp.Plan.Tasks[0].TodoID == auditID {
			t.Fatalf("expected new started writable to-do, got %+v", resp.Plan)
		}
		waitWorkspaceCond(t, "writable follow-up Agent to start", func() bool { return h.cleanupStarts() == 2 })
		h.wsMu.Lock()
		perm, _ := h.backendStarts[1]["permission_mode"].(string)
		h.wsMu.Unlock()
		if perm != "bypassPermissions" {
			t.Fatalf("follow-up Agent permission_mode = %q, want bypassPermissions", perm)
		}
	})

	t.Run("owner Start succeeds directly for closed read-only audit matched by explicit todo token", func(t *testing.T) {
		s, h := newReadonlyFollowupService(t)
		auditID, _ := startReadonlyAudit(t, s, h, "Audit auth middleware", true)
		h.setConvItems("conv1", proto.Item{
			ID: "msg_approve", TS: time.Now().UTC(), Role: "user", Kind: proto.KindText,
			Text: "Please implement the fixes from " + auditID,
		})

		out, err := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title":         "Apply auth middleware fix",
			"goal":          "Implement the owner-approved middleware fix",
			"role":          "worker",
			"machine":       "box",
			"cwd":           "/code/app",
			"workspace":     "none",
			"permission":    "bypassPermissions",
			"readonly":      false,
			"owner_step":    "irreversible",
			"why":           "box has the repository",
			"prompt":        "Apply the approved auth middleware fix and verify tests.",
			"done_when":     []string{"Fix applied and tests pass"},
			"out_of_bounds": []string{"Do not modify unrelated packages"},
			"distinct_from": []map[string]string{{
				"todo_id": auditID,
				"reason":  "Follow-up writable implementation after closed read-only audit",
			}},
		}}})
		planID := cleanupPlanID.FindString(out)
		if err != nil || planID == "" {
			t.Fatalf("Start-gated follow-up task_plan failed: err=%v out=%s", err, out)
		}

		code, body := resumeHTTPJSON(t, s, http.MethodPost, taskPlansPath+planID+"/start", map[string]any{})
		if code != http.StatusOK {
			t.Fatalf("owner Start on token-matched closed read-only follow-up returned %d, want 200; body=%s", code, body)
		}
		waitWorkspaceCond(t, "writable follow-up Agent to start", func() bool { return h.cleanupStarts() == 2 })
	})

	t.Run("non-owner auto-start and agent_start still refuse closed read-only audit with closed guidance", func(t *testing.T) {
		s, h := newReadonlyFollowupService(t)
		auditID, _ := startReadonlyAudit(t, s, h, auditTitle, true)

		// Main conversation without owner_step tries to auto-start -> must refuse without telling caller to task_scope+continues.
		out, err := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title":      auditTitle,
			"goal":       "Implement the cleanup automatically",
			"role":       "worker",
			"machine":    "box",
			"cwd":        "/code/app",
			"workspace":  "none",
			"permission": "bypassPermissions",
			"readonly":   false,
			"why":        "box has the repository",
			"prompt":     inventoryCleanupPrompt,
			"done_when":  []string{"Cleanup done"},
			"distinct_from": []map[string]string{{
				"todo_id": auditID,
				"reason":  "Try auto-starting after closed audit",
			}},
		}}})
		if err == nil {
			t.Fatalf("non-owner auto-start bypassed read-only gate for closed audit: out=%s", out)
		}
		msg := err.Error()
		for _, want := range []string{auditID, "task_scope", "distinct_from", `owner_step="irreversible"`} {
			if !strings.Contains(msg, want) {
				t.Fatalf("closed readonly refusal missing %q: %s", want, msg)
			}
		}
		if !strings.Contains(msg, "closed") && !strings.Contains(msg, "已关闭") {
			t.Fatalf("closed readonly refusal did not indicate to-do is closed: %s", msg)
		}
		if strings.Contains(msg, "continues=") {
			t.Fatalf("closed readonly refusal must not tell caller to continue closed to-do: %s", msg)
		}
		if got := h.cleanupStarts(); got != 1 {
			t.Fatalf("refused auto-start still launched an Agent: starts=%d", got)
		}

		// Direct agent_start mentioning auditID with distinct_from must also stay refused with closed guidance.
		h.setConvItems("conv1", proto.Item{
			ID: "msg_direct", TS: time.Now().UTC(), Role: "user", Kind: proto.KindText,
			Text: "Implement fixes from " + auditID,
		})
		agentOut, agentErr := runToolJSON(t, s, "conv1", "agent_start", map[string]any{
			"machine": "box",
			"cwd":     "/code/app",
			"prompt":  "Apply the fix directly",
			"distinct_from": []map[string]string{{
				"todo_id": auditID,
				"reason":  "Try direct agent_start",
			}},
		})
		if agentErr == nil {
			t.Fatalf("agent_start bypassed read-only gate for closed audit: out=%s", agentOut)
		}
		if !strings.Contains(agentErr.Error(), auditID) || !strings.Contains(agentErr.Error(), "irreversible") || strings.Contains(agentErr.Error(), "continues=") {
			t.Fatalf("unexpected agent_start closed readonly refusal: %v", agentErr)
		}
		if got := h.cleanupStarts(); got != 1 {
			t.Fatalf("refused agent_start launched an Agent: starts=%d", got)
		}
	})
}

func TestOpenReadonlyAuditPreservesStartGateAndUpgradesDistinctFromOverride(t *testing.T) {
	const auditTitle = "Audit live auth"
	s, h := newReadonlyFollowupService(t)
	openID, _ := startReadonlyAudit(t, s, h, auditTitle, false)

	// Non-owner auto-start against an OPEN read-only to-do still emits the open readonly_overlap guidance.
	_, autoErr := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
		"title":         auditTitle,
		"goal":          "Implement auth fix automatically",
		"role":          "worker",
		"machine":       "box",
		"cwd":           "/code/app",
		"workspace":     "none",
		"permission":    "bypassPermissions",
		"readonly":      false,
		"why":           "box has the repository",
		"prompt":        "Implement auth fix.",
		"done_when":     []string{"Fix implemented"},
		"distinct_from": []map[string]string{{"todo_id": openID, "reason": "separate scope"}},
	}}})
	if autoErr == nil || !strings.Contains(autoErr.Error(), "needs_user") || !strings.Contains(autoErr.Error(), "continues="+openID) {
		t.Fatalf("open read-only auto-start error = %v, want needs_user + continues=%s", autoErr, openID)
	}

	// Start-gated writable plan with distinct_from against an OPEN read-only to-do still needs explicit override on Start.
	out, err := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
		"title":         auditTitle,
		"goal":          "Implement auth fix",
		"role":          "worker",
		"machine":       "box",
		"cwd":           "/code/app",
		"workspace":     "none",
		"permission":    "bypassPermissions",
		"readonly":      false,
		"owner_step":    "irreversible",
		"why":           "box has the repository",
		"prompt":        "Implement auth fix.",
		"done_when":     []string{"Fix implemented"},
		"distinct_from": []map[string]string{{"todo_id": openID, "reason": "separate implementation"}},
	}}})
	planID := cleanupPlanID.FindString(out)
	if err != nil || planID == "" {
		t.Fatalf("Start-gated plan against open read-only failed: err=%v out=%s", err, out)
	}

	// Plain Start without allow_overlap_indices MUST still return 409 plan_overlap while the read-only audit is open.
	code, body := resumeHTTPJSON(t, s, http.MethodPost, taskPlansPath+planID+"/start", map[string]any{})
	if code != http.StatusConflict || !strings.Contains(string(body), "plan_overlap") {
		t.Fatalf("plain Start against OPEN read-only todo returned %d %s, want 409 plan_overlap", code, body)
	}

	// Retrying with allow_overlap_indices:[0] succeeds AND upgrades the existing DistinctFrom reason to the owner override wording.
	code, body = resumeHTTPJSON(t, s, http.MethodPost, taskPlansPath+planID+"/start", map[string]any{"allow_overlap_indices": []int{0}})
	if code != http.StatusOK {
		t.Fatalf("override Start against OPEN read-only todo returned %d, want 200; body=%s", code, body)
	}
	var resp struct {
		Plan assistant.TaskPlan `json:"plan"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode override start response: %v", err)
	}
	var upgraded bool
	for _, df := range resp.Plan.Tasks[0].DistinctFrom {
		if df.TodoID == openID && df.Reason == "Owner confirmed separate start" {
			upgraded = true
		}
	}
	if !upgraded {
		t.Fatalf("allow_overlap_indices did not upgrade existing DistinctFrom reason for %s: %+v", openID, resp.Plan.Tasks[0].DistinctFrom)
	}
	waitWorkspaceCond(t, "override writable Agent to start", func() bool { return h.cleanupStarts() == 2 })
}

func TestClosedReadonlyWithoutDistinctFromStillBlocksPlainOwnerStart(t *testing.T) {
	const title = "Audit sample cache"
	s, h := newReadonlyFollowupService(t)

	// Draw the writable Start-gated plan BEFORE the read-only audit exists, so it has no distinct_from declaration.
	out, err := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
		"title":      title,
		"goal":       "Clean sample cache",
		"role":       "worker",
		"machine":    "box",
		"cwd":        "/code/app",
		"workspace":  "none",
		"permission": "bypassPermissions",
		"readonly":   false,
		"owner_step": "irreversible",
		"why":        "box has the repository",
		"prompt":     inventoryCleanupPrompt,
		"done_when":  []string{"Cache cleaned"},
	}}})
	planID := cleanupPlanID.FindString(out)
	if err != nil || planID == "" {
		t.Fatalf("plan before audit failed: err=%v out=%s", err, out)
	}

	// Now run and close a read-only audit with the same title.
	auditID, _ := startReadonlyAudit(t, s, h, title, true)

	// Plain owner Start without distinct_from or allow_overlap_indices must still surface 409 plan_overlap.
	code, body := resumeHTTPJSON(t, s, http.MethodPost, taskPlansPath+planID+"/start", map[string]any{})
	if code != http.StatusConflict || !strings.Contains(string(body), "plan_overlap") {
		t.Fatalf("plain Start without distinct_from returned %d %s, want 409 plan_overlap", code, body)
	}

	// Explicit owner override succeeds and records the override provenance against auditID.
	code, body = resumeHTTPJSON(t, s, http.MethodPost, taskPlansPath+planID+"/start", map[string]any{"allow_overlap_indices": []int{0}})
	if code != http.StatusOK {
		t.Fatalf("override Start returned %d, want 200; body=%s", code, body)
	}
	var resp struct {
		Plan assistant.TaskPlan `json:"plan"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode start response: %v", err)
	}
	var recorded bool
	for _, df := range resp.Plan.Tasks[0].DistinctFrom {
		if df.TodoID == auditID && df.Reason == "Owner confirmed separate start" {
			recorded = true
		}
	}
	if !recorded {
		t.Fatalf("override Start did not record DistinctFrom for %s: %+v", auditID, resp.Plan.Tasks[0].DistinctFrom)
	}
	waitWorkspaceCond(t, "override writable Agent to start", func() bool { return h.cleanupStarts() == 2 })
}
