package larkxdm

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

type phase1Host struct {
	raw    json.RawMessage
	turns  []assistantwire.LarkxDMGuestTurn
	auditN int
}

func (h *phase1Host) ConfigRaw() json.RawMessage { return h.raw }
func (h *phase1Host) Audit(_, _ string, _ map[string]any) {
	h.auditN++
}
func (h *phase1Host) CallAssistant(_ context.Context, turn assistantwire.LarkxDMGuestTurn) error {
	h.turns = append(h.turns, turn)
	return nil
}

func phase1Message(id, sender, chat string) json.RawMessage {
	return json.RawMessage(`{"id":"` + id + `","text":"首页数据到哪天","chat_id":"` + chat +
		`","chat_kind":"direct","owner":false,"guest":{"version":1,"sender_id":"` + sender +
		`","chat_id":"` + chat + `","trigger":"agent","request_id":"` + id + `"}}`)
}

func TestReceivePhaseOneTurnCarriesRulesTogglesAndNoSummarySlugs(t *testing.T) {
	raw := json.RawMessage(`{
		"guest_dm_enabled": true, "guest_dm_mode": "auto",
		"guest_dm_allowed_senders": ["u1"], "guest_dm_allowed_chats": ["oc1"],
		"guest_dm_project_summaries": ["p1"], "guest_dm_topic_summaries": ["t1"],
		"guest_dm_owner_note": "GLOBAL",
		"guest_dm_readonly_tools": true, "guest_dm_review": "rules",
		"guest_dm_visitor_rules": [{"sender_id":"u1","chat_id":"oc1","rules":"VISITOR RULE"}]
	}`)
	h := &phase1Host{raw: raw}
	var s Service
	if _, err := s.Receive(context.Background(), h, phase1Message("om_1", "u1", "oc1")); err != nil {
		t.Fatal(err)
	}
	if len(h.turns) != 1 {
		t.Fatalf("turns = %d", len(h.turns))
	}
	turn := h.turns[0]
	if turn.VisitorRules != "VISITOR RULE" {
		t.Fatalf("visitor rules = %q", turn.VisitorRules)
	}
	if !turn.ReadOnlyTools || turn.Review != "rules" {
		t.Fatalf("readonly/review not carried: %+v", turn)
	}
	if len(turn.ProjectSlugs) != 0 || len(turn.TopicSlugs) != 0 {
		t.Fatalf("hand-written summary slugs must not be injected: %+v", turn)
	}
	if turn.OwnerNote != "GLOBAL" {
		t.Fatalf("global note should still be passed for fallback: %q", turn.OwnerNote)
	}
}

func TestReceiveCarriesGuestPromptToTurn(t *testing.T) {
	raw := json.RawMessage(`{
		"guest_dm_enabled": true, "guest_dm_mode": "auto",
		"guest_dm_allowed_senders": ["u1"], "guest_dm_allowed_chats": ["oc1"],
		"guest_dm_review": "rules", "guest_dm_prompt": "  CUSTOM-GUEST-PROTOCOL  "
	}`)
	h := &phase1Host{raw: raw}
	var s Service
	if _, err := s.Receive(context.Background(), h, phase1Message("om_gp", "u1", "oc1")); err != nil {
		t.Fatal(err)
	}
	if len(h.turns) != 1 || h.turns[0].GuestPrompt != "CUSTOM-GUEST-PROTOCOL" {
		t.Fatalf("guest prompt not trimmed and forwarded: %+v", h.turns)
	}
}

func TestReceiveMissingGuestPromptStaysEmpty(t *testing.T) {
	raw := json.RawMessage(`{
		"guest_dm_enabled": true, "guest_dm_mode": "auto",
		"guest_dm_allowed_senders": ["u1"], "guest_dm_allowed_chats": ["oc1"],
		"guest_dm_review": "rules"
	}`)
	h := &phase1Host{raw: raw}
	var s Service
	if _, err := s.Receive(context.Background(), h, phase1Message("om_old", "u1", "oc1")); err != nil {
		t.Fatal(err)
	}
	if len(h.turns) != 1 || h.turns[0].GuestPrompt != "" {
		t.Fatalf("old manifest must yield empty guest prompt: %+v", h.turns)
	}
}
