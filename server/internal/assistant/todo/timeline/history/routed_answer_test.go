package history_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/todo/timeline/history"
	"github.com/nwverse/persona/server/internal/assistant/todo/timeline/timelinewire"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestRelayedAnswerWithStructuredFieldStaysHubRelay(t *testing.T) {
	const raw = `{
		"todo": {
			"id": "todo_1",
			"created_at": "2026-12-01T10:00:00Z",
			"agents": [{"machine_id": "box", "session_id": "s1", "title": "Worker"}]
		},
		"feed": [
			{
				"id": "f_owner",
				"at": "2026-12-01T10:01:00Z",
				"kind": "routed",
				"body": {"text": "Owner direct instruction", "machine_id": "box", "session_id": "s1"}
			},
			{
				"id": "f_relay",
				"at": "2026-12-01T10:02:00Z",
				"kind": "routed",
				"body": {
					"text": "The user chose this option:\nShip PR 1 first\n\nGo on with it.",
					"relay": "answer",
					"answer": "Ship PR 1 first",
					"machine_id": "box",
					"session_id": "s1"
				}
			},
			{
				"id": "f_assistant",
				"at": "2026-12-01T10:03:00Z",
				"kind": "routed",
				"body": {"text": "Persona handoff", "from": "assistant", "machine_id": "box", "session_id": "s1"}
			}
		]
	}`
	var in timelinewire.Input
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}

	derived := history.Derive(in)
	byID := map[string]assistantwire.TodoTimelineEntry{}
	for _, rd := range derived.Rounds {
		if rd.Header != nil {
			byID[rd.Header.ID] = *rd.Header
		}
		for _, e := range rd.Entries {
			byID[e.ID] = e
		}
	}

	owner, ok := byID["feed:f_owner"]
	if !ok || owner.Type != assistantwire.TodoEntryTypeInstruction || owner.Actor.Kind != assistantwire.TodoActorKindOwner {
		t.Fatalf("owner routed entry misclassified: %+v (found=%v)", owner, ok)
	}
	relay, ok := byID["feed:f_relay"]
	if !ok || relay.Type != assistantwire.TodoEntryTypeRelay || relay.Actor.Kind != assistantwire.TodoActorKindHub {
		t.Fatalf("relayed answer entry misclassified: %+v (found=%v)", relay, ok)
	}
	persona, ok := byID["feed:f_assistant"]
	if !ok || persona.Type != assistantwire.TodoEntryTypeRelay || persona.Actor.Kind != assistantwire.TodoActorKindPersona {
		t.Fatalf("persona routed entry misclassified: %+v (found=%v)", persona, ok)
	}
}
