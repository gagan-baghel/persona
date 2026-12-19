package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

const inventoryCleanupPrompt = "Remove only cache-a and cache-b from the sample cache. Their contents cannot be recovered."
const taskPlansPath = "/api/v1/task-plans/"

var cleanupPlanID = regexp.MustCompile(`plan_[0-9a-f]+`)

type cleanupTestHub struct {
	*workspaceStartHub
	pushes atomic.Int32
}

func (h *cleanupTestHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	h.pushes.Add(1)
	return assistant.NotifyResult{}, nil
}

func (h *cleanupTestHub) cleanupStarts() int {
	h.wsMu.Lock()
	defer h.wsMu.Unlock()
	return len(h.backendStarts)
}

func newCleanupService(t *testing.T) (*assistant.Service, *cleanupTestHub) {
	t.Helper()
	h := &cleanupTestHub{workspaceStartHub: newWorkspaceStartHub("/example/home", "/code/app")}
	h.setSessions("server",
		proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/server/.persona/assistant"},
		proto.Session{SessionID: "side1", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/server/.persona/conversations/side1"},
	)
	s := assistant.New(assistant.Options{Hub: h, Logf: func(string, ...any) {}})
	requireCleanupHTTP(t, s, http.MethodPut, "/api/v1/assistant", map[string]string{"machine_id": "server", "main": "conv1"})
	return s, h
}

func requireCleanupHTTP(t *testing.T, s *assistant.Service, method, path string, body any) []byte {
	t.Helper()
	code, data := resumeHTTPJSON(t, s, method, path, body)
	if code != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, code, data)
	}
	return data
}

func planCleanup(t *testing.T, s *assistant.Service, conversation, step, prompt string) (string, error) {
	t.Helper()
	return runToolJSON(t, s, conversation, "task_plan", map[string]any{"tasks": []map[string]any{{
		"title": "Clean sample cache", "readonly": false, "owner_step": step, "role": "worker",
		"machine": "box", "cwd": "/code/app", "workspace": "none", "permission": "bypassPermissions",
		"why": "The sample cache is on this computer", "user_requested": false,
		"prompt": prompt, "goal": "Clean only the reviewed entries in the sample cache",
		"done_when": []string{prompt}, "out_of_bounds": []string{"Leave all other entries untouched"},
	}}})
}

func proposeInventoryCleanup(t *testing.T, s *assistant.Service, prompt string) string {
	t.Helper()
	out, err := planCleanup(t, s, "conv1", "irreversible", prompt)
	id := cleanupPlanID.FindString(out)
	if err != nil || id == "" {
		t.Fatalf("task_plan did not propose the cleanup: %s (%v)", out, err)
	}
	return taskPlansPath + id
}

func TestInventoryCleanupStartsFromOneCard(t *testing.T) {
	s, h := newCleanupService(t)
	path := proposeInventoryCleanup(t, s, inventoryCleanupPrompt)
	var card struct{ Plan assistant.TaskPlan }
	if err := json.Unmarshal(requireCleanupHTTP(t, s, http.MethodGet, path, nil), &card); err != nil {
		t.Fatal(err)
	}
	if card.Plan.State != "open" || card.Plan.Start == nil || card.Plan.Start.Reason != assistantwire.PlanStartReasonOwnerStep ||
		len(card.Plan.Start.Remember) != 0 || len(card.Plan.Tasks) != 1 {
		t.Fatalf("expected one task with a one-time Start, got %+v", card.Plan)
	}
	task := card.Plan.Tasks[0]
	if task.Prompt != inventoryCleanupPrompt || task.Brief == nil || len(task.Brief.Criteria) != 1 ||
		task.Brief.Criteria[0] != inventoryCleanupPrompt {
		t.Fatalf("the Start card does not show the proposed scope: %+v", task)
	}
	var feed struct{ Items []assistant.FeedItem }
	body := requireCleanupHTTP(t, s, http.MethodGet, "/api/v1/assistant/conversations/conv1/feed", nil)
	if err := json.Unmarshal(body, &feed); err != nil || len(feed.Items) != 1 ||
		feed.Items[0].Kind != "plan" || feed.Items[0].Ref != card.Plan.ID {
		t.Fatalf("expected exactly one confirmation in the feed: %+v (%v)", feed, err)
	}
	if got := h.cleanupStarts(); got != 0 {
		t.Fatalf("started before approval: %d", got)
	}
	requireCleanupHTTP(t, s, http.MethodPost, path+"/start", nil)
	waitWorkspaceCond(t, "the approved cleanup to start", func() bool { return h.cleanupStarts() == 1 })
	requireCleanupHTTP(t, s, http.MethodPost, path+"/start", nil) // Retry of the same tap.
	h.wsMu.Lock()
	defer h.wsMu.Unlock()
	if len(h.backendStarts) != 1 {
		t.Fatalf("one approval should start exactly one Agent, got %d", len(h.backendStarts))
	}
	dispatched, _ := h.backendStarts[0]["prompt"].(string)
	if !strings.Contains(dispatched, inventoryCleanupPrompt) ||
		!strings.Contains(dispatched, prompts.RenderIrreversibleTaskConstraint("English")) {
		t.Fatalf("the Agent lost the approved scope or the instruction to stop on changes: %s", dispatched)
	}
}

func TestInventoryCleanupScopeChangesNeedFreshStart(t *testing.T) {
	s, h := newCleanupService(t)
	path := proposeInventoryCleanup(t, s, inventoryCleanupPrompt)
	const expanded = "Remove cache-a, cache-b, and cache-c from the sample cache. Their contents cannot be recovered."
	for _, edit := range []struct {
		name string
		task map[string]any
	}{
		{"added target", map[string]any{"prompt": expanded}},
		{"removed target", map[string]any{"prompt": "Remove only cache-a from the sample cache. Its contents cannot be recovered."}},
		{"changed consequence", map[string]any{"prompt": "Move only cache-a and cache-b to recoverable storage."}},
		{"changed directory", map[string]any{"cwd": "/code/other"}},
		{"changed workspace", map[string]any{"workspace": "scratch"}},
		{"changed criteria", map[string]any{"done_when": []string{"Remove every sample cache entry"}}},
	} {
		ok := t.Run(edit.name, func(t *testing.T) {
			code, data := resumeHTTPJSON(t, s, http.MethodPost, path+"/start", map[string]any{"tasks": []any{edit.task}})
			if code != http.StatusBadRequest || h.cleanupStarts() != 0 {
				t.Fatalf("the old card accepted a changed scope: %d %s", code, data)
			}
		})
		if !ok {
			return
		}
	}
	withdrawCleanup(t, s, path)
	revised := proposeInventoryCleanup(t, s, expanded)
	if revised == path {
		t.Fatal("revised scope reused the old approval")
	}
	expectCleanupStopped(t, s, h, path)
	requireCleanupHTTP(t, s, http.MethodPost, revised+"/start", nil)
	waitWorkspaceCond(t, "the revised cleanup to start", func() bool { return h.cleanupStarts() == 1 })
}

func TestInventoryCleanupDismissOrWithdraw(t *testing.T) {
	t.Run("dismiss", func(t *testing.T) {
		s, h := newCleanupService(t)
		path := proposeInventoryCleanup(t, s, inventoryCleanupPrompt)
		requireCleanupHTTP(t, s, http.MethodPost, path+"/dismiss", nil)
		expectCleanupStopped(t, s, h, path)
	})
	t.Run("withdraw", func(t *testing.T) {
		s, h := newCleanupService(t)
		path := proposeInventoryCleanup(t, s, inventoryCleanupPrompt)
		withdrawCleanup(t, s, path)
		expectCleanupStopped(t, s, h, path)
	})
}

func withdrawCleanup(t *testing.T, s *assistant.Service, path string) {
	t.Helper()
	if _, err := runToolJSON(t, s, "conv1", "task_plan_withdraw", map[string]any{
		"plan_id": strings.TrimPrefix(path, taskPlansPath), "reason": "The reviewed proposal is no longer current.",
	}); err != nil {
		t.Fatal(err)
	}
}

func expectCleanupStopped(t *testing.T, s *assistant.Service, h *cleanupTestHub, path string) {
	t.Helper()
	code, data := resumeHTTPJSON(t, s, http.MethodPost, path+"/start", nil)
	if code != http.StatusConflict || h.cleanupStarts() != 0 {
		t.Fatalf("a stopped proposal could still start: %d %s", code, data)
	}
}

func TestMainPlanStartsAtOnce(t *testing.T) {
	s, h := newCleanupService(t)
	out, err := planCleanup(t, s, "conv1", "", "Write a summary of the sample files.")
	if err != nil || !strings.Contains(out, "without asking") {
		t.Fatalf("the main conversation's writable plan did not start: %s (%v)", out, err)
	}
	waitWorkspaceCond(t, "the main conversation's Agent to start", func() bool { return h.cleanupStarts() == 1 })
	if pushes := h.pushes.Load(); pushes != 0 {
		t.Fatalf("the main conversation's plan sent %d pushes", pushes)
	}
}

func TestOrdinaryConversationPlanStillWaits(t *testing.T) {
	s, h := newCleanupService(t)
	out, err := planCleanup(t, s, "side1", "", "Write a summary of the sample files.")
	if err != nil || !strings.Contains(out, "needs the user's Start") || h.cleanupStarts() != 0 {
		t.Fatalf("an ordinary conversation's writable plan did not wait: %s (%v)", out, err)
	}
}

func TestOwnerStepRefusesAnUnknownKind(t *testing.T) {
	s, _ := newCleanupService(t)
	if _, err := planCleanup(t, s, "conv1", "priority", inventoryCleanupPrompt); err == nil || !strings.Contains(err.Error(), "owner_step") {
		t.Fatalf("an unknown owner_step was taken: %v", err)
	}
}
