package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolschema"
)

func TestSchemaAdvertisementThroughServe(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "1")
	raw := json.RawMessage(`{"type":"object","properties":{"title":{"type":"string","description":"Short title"}}}`)
	tools := []proto.Tool{{Name: "ask_user", InputSchema: raw}, {Name: "todo_create", Description: "Create a task", InputSchema: raw, DeferLoading: true}}
	rec := installFoldRecorder(t, foldReplyBody(t, "", true, tools), nil)
	c := newSOTATestClient(t)
	const direct = `{"name":"ask_user","arguments":{"client_schema_hash":"forged"}}`
	const folded = `{"name":"persona_tool_call","arguments":{"name":"todo_create","arguments":{"title":"Example","client_schema_hash":"forged"}}}`
	c.request(1, "tools/list", `{}`)
	c.request(2, "tools/call", direct)
	c.request(3, "tools/call", folded)
	for i, mode := range []string{"false", "true"} {
		r := c.request(4+2*i, "tools/call", `{"name":"persona_tools_search","arguments":{"names":["todo_create"],"compact":`+mode+`}}`)
		var found struct{ Tools []sotaListedTool }
		if len(r.Result.Content) == 0 || json.Unmarshal([]byte(r.Result.Content[0].Text), &found) != nil || len(found.Tools) != 1 {
			t.Fatalf("search: %+v", r)
		}
		c.request(5+2*i, "tools/call", folded)
		calls := rec.callRequests()
		if len(calls) != 3+i || calls[0]["client_schema_hash"] != toolschema.Fingerprint(raw) || calls[1]["client_schema_hash"] != nil {
			t.Fatalf("direct or unseen: %v", calls)
		}
		call := calls[2+i]
		if call["client_schema_hash"] != toolschema.Fingerprint(found.Tools[0].InputSchema) || (call["client_schema_compact"] == true) != (i == 1) {
			t.Fatalf("discovered: %v", call)
		}
		args, _ := json.Marshal(call["args"])
		if string(args) != `{"title":"Example","client_schema_hash":"forged"}` {
			t.Fatalf("business arguments changed: %s", args)
		}
	}
}

func TestSchemaOutdatedReturnsFreshDeclaration(t *testing.T) {
	const args = `{"name":"ask_user","arguments":{}}`
	old := json.RawMessage(`{"type":"object"}`)
	fresh := json.RawMessage(`{"type":"object","properties":{"recommend":{"type":"string"}}}`)
	var sent []string
	original := dialNode
	t.Cleanup(func() { dialNode = original })
	dialNode = func(ctx context.Context, v any) ([]byte, error) {
		call := v.(map[string]any)
		if call["kind"] == "mcp.tools" {
			schema := fresh
			if len(sent) == 0 {
				schema = old
			}
			return json.Marshal(map[string]any{"tools": []proto.Tool{{Name: "ask_user", InputSchema: schema}}})
		}
		hash, _ := call["client_schema_hash"].(string)
		sent = append(sent, hash)
		ctx = toolschema.WithClient(ctx, "ask_user", hash, false, func() ([]proto.Tool, error) { return []proto.Tool{{Name: "ask_user", InputSchema: fresh}}, nil }, nil)
		if toolschema.Status(ctx, "ask_user") == toolschema.Current {
			return json.Marshal(proto.TextResult("current", false))
		}
		return json.Marshal(proto.ErrorResult(toolschema.Outdated, "recommend required", 0))
	}
	c := newSOTATestClient(t)
	c.request(1, "tools/list", `{}`)
	r := c.request(2, "tools/call", args)
	if len(r.Result.Content) != 2 || !strings.Contains(r.Result.Content[1].Text, `"recommend"`) || len(sent) != 1 {
		t.Fatalf("retry advice: %+v", r)
	}
	retry := c.request(3, "tools/call", args)
	if len(sent) != 2 || sent[0] != toolschema.Fingerprint(old) || sent[1] != toolschema.Fingerprint(fresh) || retry.Result.Content[0].Text != "current" {
		t.Fatalf("retry sent %v, reply %+v", sent, retry)
	}
}

func TestSchemaLegacySearch(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "1")
	rec := installFoldRecorder(t, foldReplyBody(t, "", true, foldMainLikeTools()), nil)
	c := newSOTATestClient(t)
	c.request(1, "tools/call", `{"name":"persona_call","arguments":{"query":"mail_send"}}`)
	c.request(2, "tools/call", `{"name":"persona_call","arguments":{"name":"mail_send","arguments":{}}}`)
	calls := rec.callRequests()
	if len(calls) != 1 || calls[0]["client_schema_hash"] == nil || calls[0]["client_schema_compact"] != true {
		t.Fatalf("legacy search: %v", calls)
	}
}
