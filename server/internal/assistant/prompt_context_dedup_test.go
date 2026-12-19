//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestPromptContextDedupSettings(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	call := func(args string) proto.ToolResult {
		return s.Tool(ctx, ToolCall{Name: "persona_settings", Arguments: json.RawMessage(args), MachineID: "server", SessionID: "conv1"})
	}
	read := func(want bool) {
		t.Helper()
		got := call(`{"action":"get","key":"assistant.prompt_context_dedup"}`)
		if got.IsError || len(got.Content) != 1 || !strings.HasPrefix(got.Content[0].Text, strconv.FormatBool(want)+" (effective: "+strconv.FormatBool(want)+",") {
			t.Fatalf("setting readback = %+v, want %t", got, want)
		}
		res := httptest.NewRecorder()
		s.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/assistant", nil))
		var view map[string]any
		if err := json.Unmarshal(res.Body.Bytes(), &view); err != nil || res.Code != http.StatusOK || view["prompt_context_dedup"] != want {
			t.Fatalf("settings API = %d with prompt_context_dedup=%v, want %t (decode: %v)", res.Code, view["prompt_context_dedup"], want, err)
		}
	}
	read(false)
	if got := call(`{"action":"set","key":"assistant.prompt_context_dedup","value":"true"}`); !got.IsError {
		t.Fatalf("setting accepted a string: %+v", got)
	}
	done := make(chan proto.ToolResult, 1)
	go func() {
		done <- call(`{"action":"set","key":"assistant.prompt_context_dedup","value":true}`)
	}()
	card, ok := awaitCard(s)
	if !ok || card.ToolName != "persona_settings" {
		t.Fatalf("owner approval card = %+v", card)
	}
	read(false)
	if _, err := s.Action(ctx, Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(`{"allow":true}`)}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.IsError {
			t.Fatalf("approved setting change = %+v", got)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	read(true)
	res := httptest.NewRecorder()
	s.ServeHTTP(res, httptest.NewRequest(http.MethodPut, "/api/v1/assistant", strings.NewReader(`{"prompt_context_dedup":false}`)))
	if res.Code != http.StatusOK {
		t.Fatalf("disabling via settings API: %d %s", res.Code, res.Body.String())
	}
	read(false)
}

func TestPromptContextDedupSuperviseWakeup(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	conflict := prompts.SuperviseEntry{ID: "todo_one", Title: "Update the build", Kind: sigPRConflict, Detail: "The delivery PR conflicts",
		DoneWhen: []string{"Build passes"}, Asked: "Use the updated build inputs.", Last: "Previous worker preview", LastAt: time.Unix(100, 0),
		Evidence: []string{"Current criterion evidence"}}
	idle := conflict
	idle.Kind, idle.Detail, idle.Last, idle.LastAt = sigIdle, "The worker left a checkpoint", "Latest worker answer", time.Unix(200, 0)
	idle.Evidence = []string{"Current criterion evidence", "Checkpoint evidence"}
	other := prompts.SuperviseEntry{ID: "todo_two", Title: "Another task", Kind: sigIdle}
	untasked := prompts.SuperviseEntry{Title: "Unbound signal", Kind: sigAgentSendReplies}
	render := func() string {
		return s.renderQueuedDigest(t.Context(), s.settings(t.Context()).Main, []prompts.SuperviseEntry{conflict, other, idle, untasked, untasked})
	}
	count := func(got, fragment string, want int) {
		t.Helper()
		if n := strings.Count(got, fragment); n != want {
			t.Errorf("count of %q = %d, want %d:\n%s", fragment, n, want, got)
		}
	}
	legacy := render()
	count(legacy, "todo_one", 2)
	count(legacy, idle.Asked, 2)
	count(legacy, "验收标准用 task_get 取原文", 2)
	count(legacy, conflict.Last, 1)
	count(legacy, idle.Last, 1)
	setSettings(t, s, func(v *Settings) { v.PromptContextDedup = ptr(true) })
	grouped := render()
	for _, fragment := range []string{"1. 任务「Update the build」（todo_one）", "2. 任务「Another task」", "signal=pr_conflict", conflict.Detail, idle.Detail,
		idle.Asked, "验收标准用 task_get 取原文", idle.Last, "Current criterion evidence", "Checkpoint evidence"} {
		count(grouped, fragment, 1)
	}
	count(grouped, "signal=idle", 2)
	count(grouped, untasked.Title, 2)
	count(grouped, conflict.Last, 0)
	setSettings(t, s, func(v *Settings) { v.PromptContextDedup = ptr(false) })
	if got := render(); got != legacy {
		t.Fatalf("explicitly disabling deduplication changed the default wakeup:\n%s", got)
	}
}
