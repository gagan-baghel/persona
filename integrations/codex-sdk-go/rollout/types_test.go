package rollout

import (
	"bytes"
	"encoding/json"
	"testing"
)

func rolloutBoolPtr(v bool) *bool { return &v }

// TestSandboxPolicyNetworkAccessSnakeCase guards the ARK P2 fix: real Codex
// rollout JSON uses the snake_case "network_access" boolean, not the
// camelCase app-server wire key or a string.
func TestSandboxPolicyNetworkAccessSnakeCase(t *testing.T) {
	t.Run("explicit false decodes as non-nil false", func(t *testing.T) {
		var sp SandboxPolicy
		if err := json.Unmarshal([]byte(`{"type":"workspace-write","network_access":false}`), &sp); err != nil {
			t.Fatal(err)
		}
		if sp.NetworkAccess == nil {
			t.Fatal("NetworkAccess is nil for explicit network_access:false")
		}
		if *sp.NetworkAccess {
			t.Fatal("NetworkAccess = true, want false")
		}
	})

	t.Run("explicit true decodes", func(t *testing.T) {
		var sp SandboxPolicy
		if err := json.Unmarshal([]byte(`{"type":"workspace-write","network_access":true}`), &sp); err != nil {
			t.Fatal(err)
		}
		if sp.NetworkAccess == nil || !*sp.NetworkAccess {
			t.Fatalf("NetworkAccess = %v, want non-nil true", sp.NetworkAccess)
		}
	})

	t.Run("missing key stays nil", func(t *testing.T) {
		var sp SandboxPolicy
		if err := json.Unmarshal([]byte(`{"type":"danger-full-access"}`), &sp); err != nil {
			t.Fatal(err)
		}
		if sp.NetworkAccess != nil {
			t.Fatalf("NetworkAccess = %v, want nil when network_access absent", *sp.NetworkAccess)
		}
	})

	t.Run("legacy camelCase key no longer decodes", func(t *testing.T) {
		var sp SandboxPolicy
		if err := json.Unmarshal([]byte(`{"type":"workspace-write","networkAccess":false}`), &sp); err != nil {
			t.Fatal(err)
		}
		if sp.NetworkAccess != nil {
			t.Fatalf("camelCase networkAccess must not populate rollout field, got %v", *sp.NetworkAccess)
		}
	})

	t.Run("marshal emits snake_case and keeps explicit false", func(t *testing.T) {
		b, err := json.Marshal(SandboxPolicy{Type: "workspace-write", NetworkAccess: rolloutBoolPtr(false)})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(b, []byte(`"network_access":false`)) {
			t.Fatalf("marshal = %s, want snake_case network_access:false", b)
		}

		b, err = json.Marshal(SandboxPolicy{Type: "danger-full-access"})
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte("network_access")) {
			t.Fatalf("marshal = %s, want network_access omitted when nil", b)
		}
	})
}

// TestTurnContextSandboxPolicyFromRolloutLine decodes a full turn_context
// envelope the way the reader does, including the explicit false.
func TestTurnContextSandboxPolicyFromRolloutLine(t *testing.T) {
	line := `{"timestamp":"2026-01-01T00:00:00Z","type":"turn_context","payload":{"model":"gpt-5","sandbox_policy":{"type":"workspace-write","network_access":false}}}`
	var envelope struct {
		Type    string      `json:"type"`
		Payload TurnContext `json:"payload"`
	}
	if err := json.Unmarshal([]byte(line), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Type != TypeTurnContext {
		t.Fatalf("type = %q, want %q", envelope.Type, TypeTurnContext)
	}
	if envelope.Payload.SandboxPolicy == nil || envelope.Payload.SandboxPolicy.NetworkAccess == nil ||
		*envelope.Payload.SandboxPolicy.NetworkAccess {
		t.Fatalf("turn context sandbox = %+v, want explicit network_access=false", envelope.Payload.SandboxPolicy)
	}
}

func TestItemTextContentIncludesCapitalizedTextBlocks(t *testing.T) {
	line := `{"timestamp":"2026-01-01T00:00:02Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"msg_1","content":[{"type":"Text","text":"First line."},{"type":"local_image","path":"/tmp/a.png"},{"type":"Text","text":"Second line."}],"phase":"final_answer"}}}`
	ev, err := Decode([]byte(line), 0)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if ev.Item == nil {
		t.Fatal("decoded AgentMessage item is nil")
	}
	want := "First line.\nSecond line."
	if got := ev.Item.TextContent(); got != want {
		t.Fatalf("TextContent() = %q, want %q", got, want)
	}
}

func TestDecodeHistoryMutationDisplayCompletions(t *testing.T) {
	t.Run("decodes display_completions, inherits turn_id, hydrates reasoning summary, ignores raw items context", func(t *testing.T) {
		line := `{"timestamp":"2026-10-28T08:43:40.492Z","ordinal":8,"type":"history_mutation","payload":{"version":1,"turn_id":"t1","operation":"append","items":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"huge context"}]}],"display_completions":[{"item":{"type":"UserMessage","id":"u1","content":[{"type":"text","text":"build the proxy"}]}},{"turn_id":"t1-override","item":{"type":"AgentMessage","id":"m1","content":[{"type":"Text","text":"Checking the repo first."}],"phase":"commentary"}},{"item":{"type":"Reasoning","id":"r1","summary":[{"type":"summary_text","text":"Inspecting layout"}]}}]}}`
		ev, err := Decode([]byte(line), 64)
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		if ev.Type != TypeHistoryMutation {
			t.Fatalf("Type = %q, want %q", ev.Type, TypeHistoryMutation)
		}
		if ev.HistoryMutation == nil {
			t.Fatal("HistoryMutation is nil")
		}
		if ev.HistoryMutation.TurnID != "t1" {
			t.Fatalf("TurnID = %q, want t1", ev.HistoryMutation.TurnID)
		}
		got := ev.HistoryMutation.DisplayCompletions
		if len(got) != 3 {
			t.Fatalf("DisplayCompletions len = %d, want 3", len(got))
		}
		if got[0].TurnID != "t1" || got[0].Item == nil || got[0].Item.Type != "UserMessage" || got[0].Item.TextContent() != "build the proxy" {
			t.Fatalf("completion[0] = %+v, want inherited turn t1 UserMessage", got[0])
		}
		if got[1].TurnID != "t1-override" || got[1].Item == nil || got[1].Item.Type != "AgentMessage" || got[1].Item.TextContent() != "Checking the repo first." {
			t.Fatalf("completion[1] = %+v, want override turn AgentMessage", got[1])
		}
		if got[2].TurnID != "t1" || got[2].Item == nil || len(got[2].Item.SummaryText) != 1 || got[2].Item.SummaryText[0] != "Inspecting layout" {
			t.Fatalf("completion[2] = %+v, want hydrated reasoning SummaryText", got[2])
		}
	})

	t.Run("history_mutation without display_completions yields empty completions and does not surface model items", func(t *testing.T) {
		line := `{"timestamp":"2026-10-28T08:42:48.752Z","ordinal":2,"type":"history_mutation","payload":{"version":1,"turn_id":"t1","operation":"append","items":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"system prompt"}]}]}}`
		ev, err := Decode([]byte(line), 12)
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		if ev.HistoryMutation == nil {
			t.Fatal("HistoryMutation is nil")
		}
		if ev.HistoryMutation.TurnID != "t1" {
			t.Fatalf("TurnID = %q, want t1", ev.HistoryMutation.TurnID)
		}
		if len(ev.HistoryMutation.DisplayCompletions) != 0 {
			t.Fatalf("DisplayCompletions = %+v, want empty", ev.HistoryMutation.DisplayCompletions)
		}
		if ev.Item != nil {
			t.Fatalf("ev.Item = %+v, want nil for history_mutation", ev.Item)
		}
	})
}
