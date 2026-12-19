package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestToolVisibilityFiltersLocalWorkSearch(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "1")
	t.Setenv("PERSONA_SESSION_ID", "assistant-test")
	t.Chdir(t.TempDir())
	for _, dir := range []string{".claude", ".agents"} {
		if err := assistantskills.Sync(filepath.Join(dir, "skills"), t.TempDir(), assistantskills.Selection{WorkGuide: true}, t.Logf); err != nil {
			t.Fatal(err)
		}
	}
	saved := dialNode
	t.Cleanup(func() { dialNode = saved })
	var hidden bool
	var forwarded int
	dialNode = func(_ context.Context, req any) ([]byte, error) {
		r := req.(map[string]any)
		if r["kind"] == "mcp.tools" {
			return json.Marshal(assistantwire.MCPLocalToolsReply{
				MCPToolsReply:  assistantwire.MCPToolsReply{Tools: []proto.Tool{{Name: "todo_get", WorkGuideTool: true}}},
				HideWorkSearch: hidden,
			})
		}
		if r["kind"] != "mcp.call" || r["name"] != workSearchName {
			t.Errorf("unexpected node call: %v", r)
		}
		forwarded++
		return json.Marshal(proto.TextResult("visibility refused", true))
	}
	listed := func(name string) bool {
		t.Helper()
		result, err := listToolsOnce(t.Context(), toolSnapshot{})
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(result.Tools, func(tool map[string]any) bool { return tool["name"] == name })
	}
	if !listed(workSearchName) {
		t.Fatal("default-open discovery hid local Work Guide search")
	}
	hidden = true
	if listed(workSearchName) || !listed("todo_get") {
		t.Fatal("the local search restriction altered unrelated work tools")
	}
	out, rpcErr := handle(t.Context(), "test", request{Method: "tools/call", Params: json.RawMessage(
		`{"name":"` + compat.MCPAllowedToolNames([]string{workSearchName}, true)[1] + `","arguments":{"query":"todo"}}`,
	)})
	raw, _ := json.Marshal(out)
	if rpcErr != nil || forwarded != 1 || !strings.Contains(string(raw), "visibility refused") {
		t.Fatalf("denied legacy search ran locally: %s, forwarded %d, error %v", raw, forwarded, rpcErr)
	}
}

func TestSearchWorkToolsResults(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "1")
	t.Setenv("PERSONA_GUEST", "")
	t.Setenv("PERSONA_TOOL_SET", "")
	t.Chdir(t.TempDir())
	for _, dir := range []string{".claude", ".agents"} {
		if err := assistantskills.Sync(filepath.Join(dir, "skills"), t.TempDir(), assistantskills.Selection{WorkGuide: true}, t.Logf); err != nil {
			t.Fatal(err)
		}
	}
	fakeNode(t, func(int) ([]byte, error) {
		return json.Marshal(assistantwire.MCPToolsReply{Tools: []proto.Tool{
			{Name: "todo_get", WorkGuideTool: true},
			{Name: "todo_delete", WorkGuideTool: true, DeferLoading: true},
			{Name: "ats_api"},
			{Name: "ATS_reports"},
			{Name: "inbox_move", DeferLoading: true},
			{Name: "ats_deferred", DeferLoading: true},
			{Name: "a2a_sessions", WorkGuideTool: true, DeferLoading: true},
			{Name: "a2a_send", WorkGuideTool: true, DeferLoading: true},
		}})
	})

	for _, tc := range []struct{ name, query, want string }{
		{"loaded guide match", "todo_get", "Already loaded in this conversation: todo_get. Call directly."},
		{"deferred guide match", "delete", "Matches: todo_delete. Use the runtime's tool search for deferred tools, then call the original tool."},
		{"mixed loaded and deferred guide matches", "todo", "Already loaded in this conversation: todo_get. Call directly. Deferred matches: todo_delete. Use the runtime's tool search to open them, then call the original tool."},
		{"work guide priority", "ats todo", "Already loaded in this conversation: todo_get. Call directly. Deferred matches: todo_delete. Use the runtime's tool search to open them, then call the original tool."},
		{"loaded name fragment", "API", "Already loaded in this conversation: ats_api. Call directly."},
		{"multiple loaded matches", "api reports", "Already loaded in this conversation: ATS_reports, ats_api. Call directly."},
		{"deferred non-guide match", "inbox", "Matches: inbox_move. Use the runtime's tool search for deferred tools, then call the original tool."},
		{"mixed loaded and deferred matches", " aTs\tapi ", "Already loaded in this conversation: ATS_reports, ats_api. Call directly. Deferred matches: ats_deferred. Use the runtime's tool search to open them, then call the original tool."},
		{"a space conversation's A2A tools", "a2a", "Matches: a2a_send, a2a_sessions. Use the runtime's tool search for deferred tools, then call the original tool."},
		{"search tool excluded", workSearchName, "No matching work tool in this conversation."},
		{"no match", "unavailable", "No matching work tool in this conversation."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := searchWorkTools(t.Context(), json.RawMessage(`{"query":`+strconv.Quote(tc.query)+`}`))
			want := map[string]any{
				"content": []map[string]any{{"type": "text", "text": tc.want}},
				"isError": false,
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("search %q = %v, want %v", tc.query, got, want)
			}
		})
	}
}

// Exercise the same list, discovery and original call handlers that a native MCP client uses.
func TestWorkGuideCatalogStableAcrossSearchAndReconnect(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "1")
	t.Setenv("PERSONA_SESSION_ID", "assistant-test")
	t.Chdir(t.TempDir())
	tools := []proto.Tool{
		{Name: "todo_get", Description: "get item", InputSchema: json.RawMessage(`{"type":"object","required":["id"]}`)},
		{Name: "todo_list", Description: "list items", DeferLoading: true},
		{Name: "other", Description: "unrelated"},
	}
	var call map[string]any
	saved := dialNode
	t.Cleanup(func() { dialNode = saved })
	dialNode = func(_ context.Context, req any) ([]byte, error) {
		r := req.(map[string]any)
		if r["kind"] == "mcp.tools" {
			return json.Marshal(map[string]any{"tools": tools})
		}
		call = r
		if r["name"] == "todo_get" && slices.ContainsFunc(tools, func(tool proto.Tool) bool { return tool.Name == "todo_get" }) {
			return json.Marshal(proto.TextResult("original handler returned the item", false))
		}
		return json.Marshal(proto.TextResult("original handler declined", true))
	}

	connect := func() (func(string, string) json.RawMessage, *syncBuf, func()) {
		in, input := io.Pipe()
		output := &syncBuf{}
		done := make(chan error, 1)
		go func() { done <- Serve(t.Context(), "test", in, output) }()
		closeClient := sync.OnceFunc(func() {
			_ = input.Close()
			if err := <-done; err != nil {
				t.Error(err)
			}
		})
		t.Cleanup(closeClient)
		requestID := 0
		return func(method, params string) json.RawMessage {
			t.Helper()
			requestID++
			id := strconv.Itoa(requestID)
			req := request{JSONRPC: "2.0", ID: json.RawMessage(id), Method: method, Params: json.RawMessage(params)}
			if err := json.NewEncoder(input).Encode(req); err != nil {
				t.Fatal(err)
			}
			var reply struct {
				ID     json.RawMessage `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *rpcError       `json:"error"`
			}
			waitFor(t, method+" reply", func() bool {
				for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
					if json.Unmarshal([]byte(line), &reply) == nil && string(reply.ID) == id {
						return true
					}
					reply.ID = nil
				}
				return false
			})
			if reply.Error != nil {
				t.Fatal(reply.Error)
			}
			return reply.Result
		}, output, closeClient
	}
	list := func(exchange func(string, string) json.RawMessage) []map[string]any {
		t.Helper()
		var result struct {
			Tools []map[string]any `json:"tools"`
		}
		if err := json.Unmarshal(exchange("tools/list", ""), &result); err != nil {
			t.Fatal(err)
		}
		return result.Tools
	}
	exchange, output, disconnect := connect()
	invoke := func(name, args string) string {
		t.Helper()
		return string(exchange("tools/call", `{"name":"`+name+`","arguments":`+args+`}`))
	}
	baseline := list(exchange)
	tools[0].WorkGuideTool, tools[1].WorkGuideTool = true, true
	if got := list(exchange); !reflect.DeepEqual(got, baseline) {
		t.Fatal("missing managed guide must retain the full catalog", got)
	}
	for _, dir := range []string{".claude", ".agents"} {
		if err := assistantskills.Sync(filepath.Join(dir, "skills"), t.TempDir(), assistantskills.Selection{WorkGuide: true}, t.Logf); err != nil {
			t.Fatal(err)
		}
	}
	initial := list(exchange)
	want := baseline
	if len(initial) != len(want)+1 || !reflect.DeepEqual(initial[:len(want)], want) || initial[len(want)]["name"] != workSearchName {
		t.Fatalf("initial catalog should contain the original tools with their original schemas and loading metadata: %v", initial)
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"todo_", []string{"Already loaded in this conversation: todo_get", "Deferred matches: todo_list"}},
		{"todo_get", []string{"Already loaded in this conversation: todo_get. Call directly."}},
		{"todo_get", []string{"Already loaded in this conversation: todo_get. Call directly."}},
		{"todo_list", []string{"Matches: todo_list."}},
	} {
		out := invoke(workSearchName, `{"query":"`+tc.query+`"}`)
		for _, want := range tc.want {
			if !strings.Contains(out, want) {
				t.Fatalf("search %q = %s, want %q", tc.query, out, want)
			}
		}
		if call != nil {
			t.Fatalf("search %q forwarded a call: %v", tc.query, call)
		}
		if got := list(exchange); !reflect.DeepEqual(got, initial) {
			t.Fatalf("search %q changed catalog: %v", tc.query, got)
		}
	}
	if strings.Contains(output.String(), "notifications/tools/list_changed") {
		t.Fatal("search notified the client of a catalog change")
	}
	disconnect()
	slices.Reverse(tools) // The manager can return the same definitions in a different order.
	exchange, _, _ = connect()
	if got := list(exchange); !reflect.DeepEqual(got, initial) {
		t.Fatalf("reconnect changed catalog: %v", got)
	}
	if out := invoke("todo_get", `{"id":"synthetic"}`); !strings.Contains(out, "original handler returned the item") {
		t.Fatalf("original tool unavailable: %s", out)
	}
	if call["kind"] != "mcp.call" || call["name"] != "todo_get" || call["session_id"] != "assistant-test" ||
		string(call["args"].(json.RawMessage)) != `{"id":"synthetic"}` {
		t.Fatalf("original call changed: %v", call)
	}
	allowed := tools
	tools = tools[:2] // The manager withdraws todo_get.
	if out := invoke(workSearchName, `{"query":"todo_get"}`); !strings.Contains(out, "No matching work tool") {
		t.Fatalf("search found a withdrawn tool: %s", out)
	}
	if out := invoke("todo_get", `{"id":"synthetic"}`); !strings.Contains(out, "original handler declined") || !strings.Contains(out, `"isError":true`) {
		t.Fatalf("original decision lost: %s", out)
	}
	tools = allowed
	slices.Reverse(tools)
	tools[0].WorkGuideTool, tools[1].WorkGuideTool = false, false
	if got := list(exchange); !reflect.DeepEqual(got, baseline) {
		t.Fatal("rollback changed original schema or loading metadata", got)
	}
	tools[0].WorkGuideTool, tools[1].WorkGuideTool = true, true
	if got := list(exchange); !reflect.DeepEqual(got, initial) {
		t.Fatal("re-enabled with a different catalog", got)
	}
	tools = append(tools, proto.Tool{Name: workSearchName, Description: "extension"})
	if got := list(exchange); len(got) != len(tools) || got[len(got)-1]["description"] != "extension" {
		t.Fatal("extension name collision", got)
	}
	invoke(workSearchName, `{}`)
	if call["name"] != workSearchName {
		t.Fatal("extension tool was intercepted", call)
	}
}
