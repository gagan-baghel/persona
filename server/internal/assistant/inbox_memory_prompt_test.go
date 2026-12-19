//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/knowledge"
)

// kb_update remains allowed for OriginInbox without popping an approval card, and continues enforcing its synchronous
// sensitivity check (kbWriteCheckOf) when sensitive information is present.
func TestInboxKBUpdateAllowedWithSensitivityCheckNoCard(t *testing.T) {
	h, _, it := handledHub(t)
	h.Service.knowledge = newKnowledge(h.Service, &knowledge.Options{Dir: t.TempDir()})
	h.f.mu.Lock()
	h.f.hello.KB = &KBSettings{}
	h.f.mu.Unlock()
	t.Cleanup(h.Service.knowledge.End)
	h.Service.originSet(t.Context(), "server", "s1", OriginInbox, it.ID, "")

	// 1. Ordinary conclusion succeeds directly with 0 approval cards.
	res := h.Service.mcpCallWithOrigin(
		t.Context(), "server", "s1", "kb_update",
		json.RawMessage(`{"kind":"projects","id":"alpha","log":"Moved Friday review to Monday."}`),
		true, OriginInbox,
	)
	if res.IsError || !strings.Contains(toolText(res), "Saved projects/alpha.") {
		t.Fatalf("OriginInbox kb_update failed: %+v", res)
	}
	if cards := len(h.Service.pendingInteractions()); cards != 0 {
		t.Fatalf("OriginInbox kb_update popped %d approval card(s), want 0", cards)
	}

	// 2. Sensitive content (tagged health by info.tag) is still refused synchronously by kbWriteCheckOf with 0 approval
	// cards and nothing saved.
	h.Service.noInfoTag = false
	h.f.fakeModel(t)
	h.f.mu.Lock()
	h.f.infoTag = `{"categories":["health"]}`
	h.f.mu.Unlock()
	sensRes := h.Service.mcpCallWithOrigin(
		t.Context(), "server", "s1", "kb_update",
		json.RawMessage(`{"kind":"projects","id":"alpha","log":"Private medical lab result."}`),
		true, OriginInbox,
	)
	if !sensRes.IsError || !strings.Contains(toolText(sensRes), "sensitive information") {
		t.Fatalf("expected sensitivity guard to refuse sensitive kb_update, got: %+v", sensRes)
	}
	if cards := len(h.Service.pendingInteractions()); cards != 0 {
		t.Fatalf("sensitive kb_update refusal popped %d approval card(s), want 0", cards)
	}
}
