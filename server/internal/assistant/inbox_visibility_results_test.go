//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func inboxVisibilityResultHub(t *testing.T, tool, raw string, cfg *assistantwire.InboxVisibilityConfig) (*inboxHub, *policyExtensions) {
	t.Helper()
	h, _, it := handledHub(t)
	base := &policyExtensions{
		read:    map[string]bool{tool: true},
		results: map[string]proto.ToolResult{tool: proto.TextResult(raw, false)},
	}
	ext := &visibilityPreflightExtensions{policyExtensions: base, tools: map[string]bool{tool: true}}
	h.Service.SetExtensions(ext)
	h.setConfig(func(c *assistantwire.InboxConfig) {
		c.Agent.ReadProfile = "source_only"
		c.Agent.ConnectorTools = []string{tool}
		c.Visibility = cfg
	})
	h.Service.originSet(t.Context(), "server", "s1", OriginInbox, it.ID, "")
	return h, base
}

func TestInboxVisibilityResultFilteringThroughToolDispatch(t *testing.T) {
	messageResults := `{"messages":[` +
		`{"message_id":"om_visible","chat_id":"oc_visible_group","chat_name":"Visible Group","chat_type":"private","chat_mode":"group","content":{"text":"VISIBLE-BODY"}},` +
		`{"message_id":"om_excluded","chat_id":"oc_excluded","chat_name":"EXCLUDED-TITLE","chat_type":"group","sender":{"name":"EXCLUDED-SENDER"},"content":{"text":"EXCLUDED-BODY"}},` +
		`{"message_id":"om_unknown","chat_name":"UNKNOWN-OWNER-TITLE","chat_type":"group","content":{"text":"UNKNOWN-OWNER-BODY"}}` +
		`],"total":99,"summary":"EXCLUDED-SUMMARY","has_more":true,"page_token":"next-page"}`
	chatResults := `{"chats":[` +
		`{"chat_id":"oc_visible_group","name":"Visible Group","chat_type":"private","chat_mode":"group"},` +
		`{"chat_id":"oc_excluded","name":"EXCLUDED-TITLE","description":"EXCLUDED-DESCRIPTION","chat_type":"group"},` +
		`{"name":"UNKNOWN-OWNER-TITLE","chat_type":"group"}` +
		`],"total":99,"excluded":{"name":"EXCLUDED-SUMMARY"}}`
	for _, tc := range []struct {
		name string
		tool string
		args string
		raw  string
		kind string
	}{
		{name: "gateway message search", tool: "lark_search", args: `{"query":"synthetic","kind":"messages"}`, raw: messageResults, kind: "messages"},
		{name: "CLI default message search", tool: "larkcli_search", args: `{"query":"synthetic"}`, raw: messageResults, kind: "messages"},
		{name: "gateway chat list", tool: "lark_chats", args: `{"filter":"at_me"}`, raw: chatResults, kind: "chats"},
		{name: "CLI chat list", tool: "larkcli_chats", args: `{"filter":"recent"}`, raw: chatResults, kind: "chats"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "lark"
			if strings.HasPrefix(tc.tool, "larkcli_") {
				source = "larkcli"
			}
			h, ext := inboxVisibilityResultHub(t, tc.tool, tc.raw, &assistantwire.InboxVisibilityConfig{
				Sources: []string{source}, Chats: []string{"oc_excluded"},
			})
			res := h.Service.mcpCallWithOrigin(t.Context(), "server", "s1", tc.tool, json.RawMessage(tc.args), true, OriginInbox)
			if res.IsError || len(ext.calls) != 1 {
				t.Fatalf("filtered call = %+v, calls=%v", res, ext.calls)
			}
			text := toolText(res)
			for _, blocked := range []string{"oc_excluded", "om_excluded", "EXCLUDED-", "om_unknown", "UNKNOWN-OWNER", `"total":99`} {
				if strings.Contains(text, blocked) {
					t.Fatalf("model-facing result contains %q: %s", blocked, text)
				}
			}
			if !strings.Contains(text, "VISIBLE-BODY") && tc.kind == "messages" || !strings.Contains(text, "Visible Group") {
				t.Fatalf("visible row was removed: %s", text)
			}
			var page map[string]json.RawMessage
			if err := json.Unmarshal([]byte(text), &page); err != nil {
				t.Fatal(err)
			}
			var rows []json.RawMessage
			if err := json.Unmarshal(page[tc.kind], &rows); err != nil || len(rows) != 1 {
				t.Fatalf("visible %s = %s, %v", tc.kind, page[tc.kind], err)
			}
			var total int
			if err := json.Unmarshal(page["total"], &total); err != nil || total != 1 {
				t.Fatalf("visible total = %s, %v", page["total"], err)
			}
			if _, leaked := page["summary"]; leaked {
				t.Fatalf("unknown top-level metadata survived: %s", text)
			}
		})
	}
}

func TestInboxVisibilityResultDirectAndMalformedRows(t *testing.T) {
	raw := `{"messages":[` +
		`{"message_id":"om_group","chat_id":"oc_group","is_group":true,"content":{"text":"VISIBLE-GROUP"}},` +
		`{"message_id":"om_null_flag","chat_id":"oc_null_flag","chat_type":"group","is_group":null,"content":{"text":"VISIBLE-NULL-FLAG"}},` +
		`{"message_id":"om_direct","chat_id":"oc_direct","chat_type":"p2p","content":{"text":"DIRECT-BODY"}},` +
		`{"message_id":"om_unknown_type","chat_id":"oc_unknown_type","chat_type":"private","content":{"text":"UNKNOWN-TYPE-BODY"}},` +
		`{"message_id":"om_conflict","chat_id":"oc_conflict","chat_type":"p2p","is_group":true,"content":{"text":"CONFLICT-BODY"}},` +
		`{"message_id":"om_conflict_group","chat_id":"oc_conflict_group","chat_type":"group","is_group":false,"content":{"text":"CONFLICT-GROUP-BODY"}},` +
		`{"message_id":"om_bad_flag","chat_id":"oc_bad_flag","chat_type":"group","is_group":"true","content":{"text":"BAD-FLAG-BODY"}},` +
		`{"message_id":7,"chat_id":"oc_bad_shape","content":{"text":"BAD-SHAPE-BODY"}},` +
		`{"chat_id":"oc_missing_message_id","chat_type":"group","content":{"text":"VISIBLE-WITHOUT-ID"}}` +
		`],"total":60}`
	h, _ := inboxVisibilityResultHub(t, "larkcli_search", raw, &assistantwire.InboxVisibilityConfig{DirectChats: true})
	res := h.Service.mcpCallWithOrigin(t.Context(), "server", "s1", "larkcli_search", json.RawMessage(`{"query":"synthetic"}`), true, OriginInbox)
	text := toolText(res)
	if res.IsError || !strings.Contains(text, "VISIBLE-GROUP") || !strings.Contains(text, "VISIBLE-NULL-FLAG") || !strings.Contains(text, "VISIBLE-WITHOUT-ID") {
		t.Fatalf("valid rows did not survive malformed siblings: %+v", res)
	}
	for _, blocked := range []string{"DIRECT-BODY", "UNKNOWN-TYPE-BODY", "CONFLICT-BODY", "CONFLICT-GROUP-BODY", "BAD-FLAG-BODY", "oc_bad_flag", "BAD-SHAPE-BODY", "oc_bad_shape", `"total":60`} {
		if strings.Contains(text, blocked) {
			t.Fatalf("direct/malformed result contains %q: %s", blocked, text)
		}
	}
	var page struct {
		Messages []json.RawMessage `json:"messages"`
		Total    int               `json:"total"`
	}
	if err := json.Unmarshal([]byte(text), &page); err != nil || len(page.Messages) != 3 || page.Total != 3 {
		t.Fatalf("filtered direct page = %+v, %v", page, err)
	}
}

func TestInboxVisibilityResultRejectsUnverifiableContent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result proto.ToolResult
	}{
		{name: "plain text", result: proto.TextResult("UNSTRUCTURED-PRIVATE-TEXT", false)},
		{name: "missing result rows", result: proto.TextResult(`{"total":1,"summary":"MISSING-ROWS-SECRET"}`, false)},
		{name: "wrong envelope", result: proto.TextResult(`[{"chat_id":"oc_excluded","text":"ARRAY-SECRET"}]`, false)},
		{name: "image", result: proto.ToolResult{Content: []proto.Content{{Type: "image", Data: "IMAGE-PRIVATE-DATA", MimeType: "image/png"}}}},
		{name: "provider error", result: proto.ErrorResult(proto.ToolErrorRateLimited, "PROVIDER-ERROR-SECRET", 17)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, _ := handledHub(t)
			base := &policyExtensions{read: map[string]bool{"lark_search": true}, results: map[string]proto.ToolResult{"lark_search": tc.result}}
			ext := &visibilityPreflightExtensions{policyExtensions: base, tools: map[string]bool{"lark_search": true}}
			h.Service.SetExtensions(ext)
			h.setConfig(func(c *assistantwire.InboxConfig) {
				c.Agent.ReadProfile = "source_only"
				c.Agent.ConnectorTools = []string{"lark_search"}
				c.Visibility = &assistantwire.InboxVisibilityConfig{Chats: []string{"oc_excluded"}}
			})
			h.Service.originSet(t.Context(), "server", "s1", OriginInbox, "synthetic-item", "")
			res := h.Service.mcpCallWithOrigin(t.Context(), "server", "s1", "lark_search", json.RawMessage(`{"query":"synthetic"}`), true, OriginInbox)
			text := toolText(res)
			if !res.IsError || text != "The chat visibility boundary could not verify this tool result." {
				t.Fatalf("unverifiable result = %+v", res)
			}
			for _, blocked := range []string{"PRIVATE", "SECRET"} {
				if strings.Contains(text, blocked) {
					t.Fatalf("provider failure leaked %q: %s", blocked, text)
				}
			}
			if tc.name == "provider error" && (res.ErrorKind != proto.ToolErrorRateLimited || res.RetryAfter != 17) {
				t.Fatalf("safe retry metadata was not preserved: %+v", res)
			}
		})
	}
}

func TestInboxVisibilityResultUsesFreshBoundaryAndStripsViews(t *testing.T) {
	raw := `{"messages":[` +
		`{"message_id":"om_visible","chat_id":"oc_visible","chat_type":"group","content":{"text":"VISIBLE"}},` +
		`{"message_id":"om_excluded","chat_id":"oc_excluded","chat_type":"group","content":{"text":"LATE-EXCLUDED-SECRET"}}` +
		`],"total":2}`
	h, base := inboxVisibilityResultHub(t, "larkcli_search", raw, nil)
	h.setConfig(func(c *assistantwire.InboxConfig) {
		c.Agent.ReadProfile = ""
		c.Agent.ConnectorTools = nil
	})
	base.results["larkcli_search"] = proto.ToolResult{
		Content:   []proto.Content{{Type: "text", Text: raw}},
		ToolViews: make([]wire.View, 1),
	}
	base.afterCall = func() {
		h.setConfig(func(c *assistantwire.InboxConfig) {
			c.Visibility = &assistantwire.InboxVisibilityConfig{Sources: []string{"larkcli"}, Chats: []string{"oc_excluded"}}
		})
	}
	res := h.Service.mcpCallWithOrigin(t.Context(), "server", "s1", "larkcli_search", json.RawMessage(`{"query":"synthetic"}`), true, OriginInbox)
	if res.IsError || strings.Contains(toolText(res), "LATE-EXCLUDED-SECRET") || !strings.Contains(toolText(res), "VISIBLE") {
		t.Fatalf("result did not use the boundary enabled during the call: %+v", res)
	}
	if len(res.ToolViews) != 0 {
		t.Fatalf("provider views bypassed result filtering: %+v", res.ToolViews)
	}
}

func TestInboxVisibilityResultWithoutControlsPreservesProviderBytes(t *testing.T) {
	raw := "{\n  \"messages\": [{\"chat_id\":\"oc_direct\",\"chat_type\":\"p2p\",\"content\":{\"text\":\"UNCHANGED-PRIVATE\"}}], \"total\": 7\n}"
	h, _ := inboxVisibilityResultHub(t, "lark_search", raw, nil)
	h.setConfig(func(c *assistantwire.InboxConfig) {
		c.Agent.ReadProfile = ""
		c.Agent.ConnectorTools = nil
	})
	res := h.Service.mcpCallWithOrigin(t.Context(), "server", "s1", "lark_search", json.RawMessage(`{"query":"synthetic"}`), true, OriginInbox)
	if res.IsError || toolText(res) != raw {
		t.Fatalf("no-controls result changed: %+v", res)
	}
}
