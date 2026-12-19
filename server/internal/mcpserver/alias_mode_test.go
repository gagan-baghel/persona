package mcpserver

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// Legacy alias mode (#23568): the node marks the legacy pre-rename alias
// MCP registration with PERSONA_MCP_ALIAS=1. That process must advertise EXACTLY the
// two fold meta-tools — never the full catalog under the old namespace — while
// search and persona_tool_call still dispatch by the original name against a
// manager reply that did not even send folding:true (old hub/manager window).

func aliasListNames(t *testing.T) []string {
	t.Helper()
	res, rerr := handle(context.Background(), "test", listRequest())
	if rerr != nil {
		t.Fatalf("tools/list: %+v", rerr)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(parsed.Tools))
	for _, tool := range parsed.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestAliasModeAdvertisesExactlyTwoMetaTools(t *testing.T) {
	t.Setenv("PERSONA_MCP_ALIAS", "1")

	t.Run("non-folding manager reply still collapses to meta pair", func(t *testing.T) {
		tools := foldMainLikeTools() // includes eager-shaped and deferred tools
		body := foldReplyBody(t, "r", false, tools)
		installFoldRecorder(t, body, nil)

		names := aliasListNames(t)
		want := []string{foldSearchTool, foldCallTool}
		if !slices.Equal(names, want) {
			t.Fatalf("alias tools/list names = %v, want exactly %v", names, want)
		}
	})

	t.Run("folding reply core set is not advertised in alias mode", func(t *testing.T) {
		tools := foldMainLikeTools()
		body := foldReplyBody(t, "r", true, tools) // ask_user/kb_search/todo_list are core here
		installFoldRecorder(t, body, nil)

		names := aliasListNames(t)
		want := []string{foldSearchTool, foldCallTool}
		if !slices.Equal(names, want) {
			t.Fatalf("alias must suppress the folding core prefix too: %v", names)
		}
	})

	t.Run("meta names present in the reply are not duplicated", func(t *testing.T) {
		tools := append(foldMainLikeTools(),
			foldNodeTool{Name: foldSearchTool, Description: "synthetic echo", InputSchema: json.RawMessage(`{"type":"object"}`)},
			foldNodeTool{Name: foldCallTool, Description: "synthetic echo", InputSchema: json.RawMessage(`{"type":"object"}`)},
		)
		body := foldReplyBody(t, "r", false, tools)
		installFoldRecorder(t, body, nil)
		names := aliasListNames(t)
		if counts := map[string]int{}; len(names) == 2 {
			for _, n := range names {
				counts[n]++
			}
			if counts[foldSearchTool] != 1 || counts[foldCallTool] != 1 {
				t.Fatalf("meta tools must appear exactly once: %v", names)
			}
		} else {
			t.Fatalf("alias list = %v, want exactly the two meta tools", names)
		}
	})
}

// In alias mode the meta dispatch works even when the manager did not mark the
// reply folding: the alias server builds its fold snapshot from every tool and
// unpacks persona_tool_call to the original mcp.call chain (with via:"fold").
func TestAliasModeCallDispatchesByOriginalNameWithoutManagerFolding(t *testing.T) {
	t.Setenv("PERSONA_MCP_ALIAS", "1")
	tools := foldMainLikeTools() // mail_send is a deferred fixture tool
	body := foldReplyBody(t, "r", false, tools)
	rec := installFoldRecorder(t, body, nil)

	res, rerr := handle(context.Background(), "test", foldCallRequest(t, foldCallTool,
		map[string]any{"name": "mail_send", "arguments": map[string]any{"to": "a@example.com"}}))
	if rerr != nil {
		t.Fatalf("alias fold call: %+v", rerr)
	}
	if text, isError := foldResultText(t, res); isError || !strings.Contains(text, "node-ok") {
		t.Fatalf("alias call result = %q isError=%v", text, isError)
	}
	calls := rec.callRequests()
	if len(calls) != 1 {
		t.Fatalf("mcp.call requests = %d, want 1", len(calls))
	}
	if calls[0]["name"] != "mail_send" {
		t.Fatalf("outgoing name = %v, want mail_send", calls[0]["name"])
	}
	if calls[0]["via"] != "fold" {
		t.Fatalf("via marker = %v, want fold", calls[0]["via"])
	}
}

// Alias-mode search reads the same local snapshot and returns the folded tools'
// schemas (the discovery half of the alias contract).
func TestAliasModeSearchReturnsFoldedTools(t *testing.T) {
	t.Setenv("PERSONA_MCP_ALIAS", "1")
	tools := foldMainLikeTools()
	body := foldReplyBody(t, "r", false, tools)
	installFoldRecorder(t, body, nil)

	res, rerr := handle(context.Background(), "test", foldCallRequest(t, foldSearchTool,
		map[string]any{"query": "mail", "limit": 10}))
	if rerr != nil {
		t.Fatalf("alias search: %+v", rerr)
	}
	text, isError := foldResultText(t, res)
	if isError {
		t.Fatalf("alias search error: %s", text)
	}
	var reply struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal([]byte(text), &reply); err != nil {
		t.Fatalf("search reply not JSON: %v\n%s", err, text)
	}
	names := make([]string, 0, len(reply.Tools))
	for _, tool := range reply.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Contains(names, "mail_send") {
		t.Fatalf("alias search results %v must include mail_send", names)
	}
}

// Without the marker the same non-folding reply keeps the legacy full list shape
// (the alias behavior is strictly opt-in via the env marker).
func TestWithoutAliasMarkerListIsUnchanged(t *testing.T) {
	// Ensure no ambient marker from another test leaks (t.Setenv restores, but be explicit).
	t.Setenv("PERSONA_MCP_ALIAS", "")
	tools := foldMainLikeTools()
	body := foldReplyBody(t, "r", false, tools)
	installFoldRecorder(t, body, nil)
	names := aliasListNames(t)
	if slices.Contains(names, foldCallTool) || slices.Contains(names, foldSearchTool) {
		t.Fatalf("non-alias non-fold list must not synthesize meta tools: %v", names)
	}
	if len(names) != len(tools) {
		t.Fatalf("non-alias list names = %d, want all %d fixture tools: %v", len(names), len(tools), names)
	}
}
