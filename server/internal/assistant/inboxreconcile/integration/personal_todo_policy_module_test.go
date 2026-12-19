//go:build !persona_core_only && !persona_without_personal_todos

package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/modapi"
	_ "github.com/nwverse/persona/server/internal/modules/all"
)

func TestInboxPolicyPersonalTodoListEndToEndExecution(t *testing.T) {
	var personalMod modapi.Module
	for _, m := range kernel.Builtin() {
		if m.Info().ID == modapi.PersonalTodosModule {
			personalMod = m
			break
		}
	}
	if personalMod == nil {
		t.Fatal("personal-todos module was not registered in kernel.Builtin()")
	}

	svc, _, _ := newPersonalTodoPolicyHarness(t, []modapi.Module{personalMod})

	// Seed a real personal to-do item through the owner HTTP route.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/todos", strings.NewReader(`{"title":"Confirm quarterly budget","notes":"Check figures before Friday"}`))
	req.Header.Set(assistant.RoleHeader, "full")
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/todos: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var seeded struct {
		Todo struct {
			ID string `json:"id"`
		} `json:"todo"`
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &seeded); err != nil {
		t.Fatalf("decode seeded todo: %v", err)
	}
	seededID := seeded.Todo.ID
	if seededID == "" {
		seededID = seeded.ID
	}
	if seededID == "" {
		t.Fatalf("POST /api/v1/todos returned no id: %s", rec.Body.String())
	}

	type personalListResponse struct {
		Items []modapi.PersonalTodo `json:"items"`
	}
	decodeList := func(label string, resBody string) personalListResponse {
		t.Helper()
		var out personalListResponse
		if err := json.Unmarshal([]byte(resBody), &out); err != nil {
			t.Fatalf("%s decode personal_todo_list response %q: %v", label, resBody, err)
		}
		return out
	}

	// Execute personal_todo_list via real mcp.call from an origin:inbox handling session.
	mcpList := callInboxPolicyMCP(t, svc, "s-inbox", assistant.OriginInbox, "personal_todo_list", nil)
	if mcpList.IsError {
		t.Fatalf("mcp.call personal_todo_list from origin:inbox failed: %s", policyResultText(mcpList))
	}
	listed := decodeList("mcp.call", policyResultText(mcpList))
	if len(listed.Items) != 1 || string(listed.Items[0].ID) != seededID ||
		listed.Items[0].Title != "Confirm quarterly budget" || listed.Items[0].Notes != "Check figures before Friday" ||
		!listed.Items[0].DoneAt.IsZero() {
		t.Fatalf("unexpected mcp.call personal_todo_list items: %+v", listed.Items)
	}

	// Direct svc.Tool call from the recorded origin:inbox session also succeeds.
	toolList := svc.Tool(t.Context(), assistant.ToolCall{
		MachineID: "server",
		SessionID: "s-inbox",
		Name:      "personal_todo_list",
		Arguments: json.RawMessage(`{}`),
	})
	if toolList.IsError {
		t.Fatalf("Tool personal_todo_list from origin:inbox failed: %s", policyResultText(toolList))
	}
	listedDirect := decodeList("Tool", policyResultText(toolList))
	if len(listedDirect.Items) != 1 || string(listedDirect.Items[0].ID) != seededID {
		t.Fatalf("unexpected direct Tool personal_todo_list items: %+v", listedDirect.Items)
	}

	// All four mutating/delegating tools remain refused without mutating state.
	mutations := []struct {
		name string
		args string
	}{
		{"personal_todo_create", `{"title":"Unauthorized item"}`},
		{"personal_todo_update", `{"id":"` + seededID + `","notes":"Mutated by inbox"}`},
		{"personal_todo_complete", `{"id":"` + seededID + `"}`},
		{"personal_todo_delegate", `{"id":"` + seededID + `"}`},
	}
	for _, tc := range mutations {
		mcpRes := callInboxPolicyMCP(t, svc, "s-inbox", assistant.OriginInbox, tc.name, json.RawMessage(tc.args))
		if !mcpRes.IsError || !strings.Contains(policyResultText(mcpRes), "Use inbox_suggest") {
			t.Fatalf("mcp.call %s was not refused: isError=%v text=%q", tc.name, mcpRes.IsError, policyResultText(mcpRes))
		}
		directRes := svc.Tool(t.Context(), assistant.ToolCall{
			MachineID: "server",
			SessionID: "s-inbox",
			Name:      tc.name,
			Arguments: json.RawMessage(tc.args),
		})
		if !directRes.IsError || !strings.Contains(policyResultText(directRes), "Use inbox_suggest") {
			t.Fatalf("Tool %s was not refused: isError=%v text=%q", tc.name, directRes.IsError, policyResultText(directRes))
		}
	}

	// Re-read personal_todo_list and verify zero state changes occurred.
	after := callInboxPolicyMCP(t, svc, "s-inbox", assistant.OriginInbox, "personal_todo_list", nil)
	if after.IsError {
		t.Fatalf("post-refusal personal_todo_list failed: %s", policyResultText(after))
	}
	listedAfter := decodeList("after", policyResultText(after))
	if len(listedAfter.Items) != 1 || string(listedAfter.Items[0].ID) != seededID ||
		listedAfter.Items[0].Title != "Confirm quarterly budget" ||
		listedAfter.Items[0].Notes != "Check figures before Friday" ||
		!listedAfter.Items[0].DoneAt.IsZero() {
		t.Fatalf("refused mutations altered personal to-dos: %+v", listedAfter.Items)
	}
}
