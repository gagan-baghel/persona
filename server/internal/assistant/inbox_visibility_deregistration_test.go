//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestInboxVisibilityResultFailsClosedWhenProviderDisappears(t *testing.T) {
	h, _, it := handledHub(t)
	raw := `{"messages":[{"message_id":"om_excluded","chat_id":"oc_excluded","chat_type":"group","content":{"text":"DEREGISTERED-SECRET"}}],"total":1}`
	base := &policyExtensions{
		read:    map[string]bool{"acme_search": true},
		results: map[string]proto.ToolResult{"acme_search": proto.TextResult(raw, false)},
	}
	ext := &visibilitySourceExtensions{
		policyExtensions: base,
		sources:          map[string]string{"acme_search": "acme"},
		preflight:        map[string]bool{"acme_search": true},
	}
	h.Service.SetExtensions(ext)
	h.setConfig(func(c *assistantwire.InboxConfig) {
		c.Agent.ReadProfile = "source_only"
		c.Agent.ConnectorTools = []string{"acme_search"}
		c.Visibility = &assistantwire.InboxVisibilityConfig{Sources: []string{"acme"}, Chats: []string{"oc_excluded"}}
	})
	h.Service.originSet(t.Context(), "server", "s1", OriginInbox, it.ID, "")
	base.afterCall = func() { delete(ext.sources, "acme_search") }
	res := h.Service.mcpCallWithOrigin(t.Context(), "server", "s1", "acme_search", json.RawMessage(`{"query":"synthetic"}`), true, OriginInbox)
	if !res.IsError || toolText(res) != "The chat visibility boundary could not verify this tool result." || strings.Contains(toolText(res), "DEREGISTERED-SECRET") {
		t.Fatalf("provider deregistration bypassed result filtering: %+v", res)
	}
	if len(base.calls) != 1 {
		t.Fatalf("provider calls = %v, want one", base.calls)
	}
}
