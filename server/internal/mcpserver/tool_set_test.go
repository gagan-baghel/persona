package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// A background supervisor's round starts its Persona server with PERSONA_TOOL_SET (node/assistant_round.go): mcp.tools
// carries it to the node, which passes it on for the manager to narrow the list. Without it nothing is sent, as before.
func TestListToolsSendsToolSet(t *testing.T) {
	old := dialNode
	t.Cleanup(func() { dialNode = old })
	var asked map[string]any
	dialNode = func(_ context.Context, req any) ([]byte, error) {
		asked, _ = req.(map[string]any)
		return []byte(`{"tools":[{"name":"task_review"}]}`), nil
	}
	t.Setenv("PERSONA_ASSISTANT", "1")
	t.Setenv("PERSONA_SESSION_ID", "11111111-2222-3333-4444-555555555555")

	t.Setenv("PERSONA_TOOL_SET", "supervise")
	tools, err := listToolsOnce(context.Background(), toolSnapshot{})
	if err != nil || len(tools.Tools) != 1 {
		t.Fatalf("tools %v, %v", tools, err)
	}
	if asked["kind"] != "mcp.tools" || asked["tool_set"] != "supervise" || asked["assistant"] != true {
		t.Fatalf("asked %v", asked)
	}

	t.Setenv("PERSONA_TOOL_SET", "")
	if _, err := listToolsOnce(context.Background(), toolSnapshot{}); err != nil {
		t.Fatal(err)
	}
	if _, set := asked["tool_set"]; set {
		t.Fatalf("a tool set was sent without one: %v", asked)
	}
}

func TestDesktopScopeSendsMCPScopeAndInstructions(t *testing.T) {
	old := dialNode
	t.Cleanup(func() { dialNode = old })
	var requests []map[string]any
	dialNode = func(_ context.Context, req any) ([]byte, error) {
		m, _ := req.(map[string]any)
		requests = append(requests, m)
		if m["kind"] == "mcp.tools" {
			return []byte(`{"tools":[{"name":"web_publish"}]}`), nil
		}
		return []byte(`{"content":[{"type":"text","text":"draft created"}]}`), nil
	}
	t.Setenv("PERSONA_MCP_SCOPE", "desktop")

	initRes, rerr := handle(context.Background(), "1.0.0", request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`1`),
		Method:  "initialize",
		Params:  json.RawMessage(`{"protocolVersion":"2025-06-18"}`),
	})
	if rerr != nil {
		t.Fatalf("initialize error: %+v", rerr)
	}
	initMap, _ := initRes.(map[string]any)
	inst, _ := initMap["instructions"].(string)
	if !strings.Contains(inst, "web_publish") || strings.Contains(inst, "phone_*") || strings.Contains(inst, "mail_*") {
		t.Fatalf("desktop initialize instructions = %q, want web_publish without phone_*/mail_*", inst)
	}
	// Desktop initialize must not probe tools/list for folding.
	if len(requests) != 0 {
		t.Fatalf("desktop initialize probed node unexpectedly: %+v", requests)
	}

	snap, err := listToolsOnce(context.Background(), toolSnapshot{})
	if err != nil || len(snap.Tools) != 1 || snap.Tools[0]["name"] != "web_publish" {
		t.Fatalf("desktop listToolsOnce = %+v, err=%v", snap, err)
	}
	if len(requests) != 1 || requests[0]["kind"] != "mcp.tools" || requests[0]["mcp_scope"] != "desktop" {
		t.Fatalf("desktop mcp.tools request = %+v", requests)
	}

	_, rerr = handle(context.Background(), "1.0.0", request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`2`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"web_publish","arguments":{"action":"list"},"_meta":{"conversationId":"11111111-2222-3333-4444-555555555555"}}`),
	})
	if rerr != nil {
		t.Fatalf("tools/call error: %+v", rerr)
	}
	if len(requests) != 2 || requests[1]["kind"] != "mcp.call" || requests[1]["mcp_scope"] != "desktop" || requests[1]["mcp_conversation_id"] != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("desktop mcp.call request = %+v", requests)
	}
}

func TestInitializeInstructionsGuideCanonicalPersonaServerName(t *testing.T) {
	old := dialNode
	t.Cleanup(func() { dialNode = old })
	dialNode = func(_ context.Context, _ any) ([]byte, error) {
		return []byte(`{"tools":[]}`), nil
	}
	t.Setenv("PERSONA_MCP_SCOPE", "")
	initRes, rerr := handle(context.Background(), "1.0.0", request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`1`),
		Method:  "initialize",
		Params:  json.RawMessage(`{"protocolVersion":"2025-06-18"}`),
	})
	if rerr != nil {
		t.Fatalf("initialize error: %+v", rerr)
	}
	inst, _ := initRes.(map[string]any)["instructions"].(string)
	if !strings.Contains(inst, `canonical MCP server name "persona"`) || !strings.Contains(inst, `persona_<hash>`) {
		t.Fatalf("initialize instructions missing canonical server guidance: %q", inst)
	}
}
