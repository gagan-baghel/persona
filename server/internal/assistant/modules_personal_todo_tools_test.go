package assistant

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestPersonalTodoToolsStayDeferred(t *testing.T) {
	names := []string{"personal_todo_list", "personal_todo_create", "personal_todo_update", "personal_todo_complete", "personal_todo_delegate"}
	st := &memStore{}
	list := func(e *todoEnv) []proto.Tool {
		t.Helper()
		devices := newFleetDevs()
		devices.add("macbook", "Mac")
		e.s.devs = devices
		e.f.mu.Lock()
		e.f.hello.Assistant.MachineID = "macbook"
		e.f.mu.Unlock()
		out := privacyRequest(t, e.s, "macbook", "mcp.tools", map[string]any{"assistant": true, "session_id": "owner"})
		tools, ok := out.(map[string]any)["tools"].([]proto.Tool)
		if !ok || !slices.ContainsFunc(tools, func(tool proto.Tool) bool { return tool.Name == "todo_list" }) {
			t.Fatal("the assistant tool list is missing its legacy to-do tool")
		}
		return tools
	}
	check := func(tools []proto.Tool, expected []string, deferred bool) []string {
		t.Helper()
		var found, standing []string
		for _, tool := range tools {
			if strings.HasPrefix(tool.Name, "personal_todo_") {
				found = append(found, tool.Name)
				if tool.DeferLoading != deferred {
					t.Errorf("%s deferred = %v, want %v", tool.Name, tool.DeferLoading, deferred)
				}
			}
			if !tool.DeferLoading {
				standing = append(standing, tool.Name)
			}
		}
		if !slices.Equal(found, expected) {
			t.Errorf("personal tools = %v, want %v", found, expected)
		}
		return standing
	}
	setPersonalModule(t, st, true, ModuleSwitch{})
	live := personalTodoEnv(t, st)
	baseline := check(list(live), nil, true)
	if !personalModuleCompiled() {
		return
	}
	switchTestModule(t, live.s, personalModuleID, true)
	if standing := check(list(live), names, true); !slices.Equal(standing, baseline) {
		t.Fatalf("enabling Personal To-dos changed the standing tools: %v -> %v", baseline, standing)
	}
	switchTestModule(t, live.s, personalModuleID, false)
	check(list(live), nil, true)
	if _, err := live.s.runTool(t.Context(), "macbook", "owner", "personal_todo_list", nil); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("hot-disabled tool call error = %v", err)
	}
	switchTestModule(t, live.s, personalModuleID, true)
	check(list(live), names, true)
	mustDo(t, st.PutSetting(t.Context(), settingsKey, map[string]bool{"tasks_kernel": true, "load_all_tools": true}))
	check(list(personalTodoEnv(t, st)), names, false)
}

func TestPersonalTodoToolsUseTheChecklistAndDelegation(t *testing.T) {
	if !personalModuleCompiled() {
		t.Skip("personal-todos is excluded from this build")
	}
	st := repositorystore.New(todoTestDB(t))
	setPersonalModule(t, st, true, ModuleSwitch{Enabled: []string{personalModuleID}})
	e := personalTodoEnv(t, st)
	ctx := t.Context()
	call := func(name, args string, out any) {
		t.Helper()
		result := e.s.Tool(ctx, ToolCall{Name: name, MachineID: "macbook", SessionID: "owner", Arguments: json.RawMessage(args)})
		if result.IsError || len(result.Content) == 0 {
			t.Fatalf("%s: %+v", name, result)
		}
		if err := json.Unmarshal([]byte(result.Content[0].Text), out); err != nil {
			t.Fatalf("%s result: %v", name, err)
		}
	}
	var created personalItemResponse
	call("personal_todo_create", `{"title":"Book a table","due_date":"2026-12-06"}`, &created)
	id := string(created.Item.ID)
	var updated personalItemResponse
	call("personal_todo_update", `{"id":"`+id+`","notes":"For two","due_date":""}`, &updated)
	if updated.Item.ID != created.Item.ID || updated.Item.Notes != "For two" || updated.Item.DueDate != "" {
		t.Fatalf("updated checklist item: %+v", updated.Item)
	}
	var delegated personalDelegationResponse
	call("personal_todo_delegate", `{"id":"`+id+`"}`, &delegated)
	if delegated.TaskID == "" || delegated.TaskID.String() == id {
		t.Fatalf("MCP delegation: %+v", delegated)
	}
	if _, err := e.s.reusableTodo(ctx, "owner", delegated.TaskID.String(), false); err != nil {
		t.Fatalf("the originating Assistant cannot plan on its delegated task: %v", err)
	}
	if got := personalRequest[personalDelegationResponse](t, e, "POST", personalItems+"/"+id+"/delegate", "", 200); got != delegated {
		t.Fatalf("HTTP and MCP disagree about the task: %+v, %+v", got, delegated)
	}
	var completed personalItemResponse
	call("personal_todo_complete", `{"id":"`+id+`"}`, &completed)
	if completed.Item.ID != created.Item.ID || completed.Item.DoneAt.IsZero() || e.get(delegated.TaskID.String()).DoneAt != nil {
		t.Fatalf("completing the checklist item affected the task: %+v", completed.Item)
	}
	var list personalListResponse
	call("personal_todo_list", `{}`, &list)
	if len(list.Items) != 1 || list.Items[0].ID != created.Item.ID || list.Items[0].DoneAt.IsZero() {
		t.Fatalf("listed checklist items: %+v", list.Items)
	}
}
