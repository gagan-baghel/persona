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
