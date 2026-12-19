package traexstore

import (
	"testing"

	"github.com/nwverse/persona/integrations/codex-sdk-go/rollout"
)

// P2-7: id-less legacy agent_message records get distinct position identities
// for distinct records but a stable identity on repeated scans of one record.
func TestRound2LegacyAgentMessageIdentity(t *testing.T) {
	first := legacyAgentMessageID(agentEvent("turn-1", 120, "same reply"))
	second := legacyAgentMessageID(agentEvent("turn-2", 240, "same reply"))
	if first == "" || second == "" {
		t.Fatalf("expected synthetic ids, got %q %q", first, second)
	}
	if first == second {
		t.Fatalf("identical text in different turns collapsed to %q", first)
	}
	// Re-scanning the same physical line is stable.
	if again := legacyAgentMessageID(agentEvent("turn-1", 120, "same reply")); again != first {
		t.Fatalf("same record id unstable: %q vs %q", again, first)
	}

	// eventToItems projects the synthetic id onto the wire item.
	ev := agentEvent("turn-9", 77, "legacy text")
	items := eventToItems(ev, 1)
	if len(items) != 1 || items[0].ID == "" {
		t.Fatalf("expected one id-bearing item, got %+v", items)
	}
}

func agentEvent(turnID string, offset int64, text string) *rollout.Event {
	return &rollout.Event{Offset: offset, PayloadType: rollout.PayloadAgentMessage,
		Message: &rollout.MessageEvent{Type: rollout.PayloadAgentMessage, TurnID: turnID, Message: text}}
}
