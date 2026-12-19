package approval

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestDurableRoundTripAndCanonicalization(t *testing.T) {
	d, err := NewDurable(FamilyExtConnector, "mail_send", json.RawMessage(`{"subject":"Hi","to":[{"email":"someone@example.com"}],"account_id":"acc1"}`))
	if err != nil {
		t.Fatalf("NewDurable: %v", err)
	}
	d, err = d.WithMeta(map[string]any{"connector_id": "mail", "confirm_each": false})
	if err != nil {
		t.Fatalf("WithMeta: %v", err)
	}
	created := time.Date(2026, 12, 3, 6, 0, 0, 0, time.UTC)
	expires := created.Add(24 * time.Hour)
	d = d.WithOrigin("mac", "s1").
		WithPolicy(proto.DecisionOutward, true, false).
		WithOccurrence("ix_123", created, expires).
		WithIdempotencyToken("prep:ix_123").
		WithOutcomeText("mac\x00s1\x00setting\x00assistant.notes", "denied text", "unanswered text")

	// Canonical JSON sorts object keys deterministically.
	wantArgs := `{"account_id":"acc1","subject":"Hi","to":[{"email":"someone@example.com"}]}`
	if string(d.CanonicalArgs()) != wantArgs {
		t.Fatalf("CanonicalArgs = %s, want %s", d.CanonicalArgs(), wantArgs)
	}

	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	if string(raw) == "" || bytes.Contains(raw, []byte(`\u0000`)) {
		t.Fatalf("MarshalJSON emitted PostgreSQL-invalid NUL escape: %s", raw)
	}
	var got Durable
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if got.Version() != DurableVersion ||
		got.Family() != FamilyExtConnector ||
		got.ToolName() != "mail_send" ||
		string(got.CanonicalArgs()) != wantArgs ||
		got.MachineID() != "mac" ||
		got.SessionID() != "s1" ||
		got.DecisionClass() != proto.DecisionOutward ||
		!got.Private() ||
		got.Redacted() ||
		got.InteractionID() != "ix_123" ||
		got.IdempotencyToken() != "prep:ix_123" ||
		got.Replacement() != "mac\x00s1\x00setting\x00assistant.notes" ||
		got.Denied() != "denied text" ||
		got.Unanswered() != "unanswered text" ||
		!got.CreatedAt().Equal(created) ||
		!got.ExpiresAt().Equal(expires) {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
}

func TestDurableRejectsCredentialsAndUnsupportedVersion(t *testing.T) {
	badPayloads := []string{
		`{"password":"secret"}`,
		`{"nested":{"api_key":"sk-123"}}`,
		`{"token":"abc"}`,
		`{"authorization":"Bearer xyz"}`,
		`{"value":{"key":"nested-secret-key"}}`,
	}
	for _, payload := range badPayloads {
		if _, err := NewDurable(FamilyExtConnector, "sample_write", json.RawMessage(payload)); !errors.Is(err, ErrContainsCredentials) {
			t.Errorf("NewDurable(%s) err = %v, want ErrContainsCredentials", payload, err)
		}
	}

	// Non-credential structural keys remain allowed.
	for _, payload := range []string{
		`{"action":"set","key":"assistant.notes","value":"hello"}`,
		`{"channel":"larkcli","target":"oc_1","text":"hi","idempotency_key":"k1"}`,
		`{"session_key":"agent-1","text":"hello"}`,
	} {
		if _, err := NewDurable(FamilyAssistantSetting, "persona_settings", json.RawMessage(payload)); err != nil {
			t.Errorf("NewDurable(%s) unexpectedly failed: %v", payload, err)
		}
	}

	// Meta also rejects credentials.
	base, err := NewDurable(FamilyExtConnector, "mail_send", json.RawMessage(`{"text":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := base.WithMeta(map[string]any{"access_token": "tok"}); !errors.Is(err, ErrContainsCredentials) {
		t.Fatalf("WithMeta with credential err = %v, want ErrContainsCredentials", err)
	}

	// Unknown version fails closed.
	var decoded Durable
	if err := json.Unmarshal([]byte(`{"version":99,"family":"extmgr.connector","tool_name":"mail_send","canonical_args":{}}`), &decoded); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("Unmarshal unsupported version err = %v, want ErrUnsupportedVersion", err)
	}
	// Embedded credential in persisted envelope fails closed on unmarshal.
	if err := json.Unmarshal([]byte(`{"version":1,"family":"extmgr.connector","tool_name":"mail_send","canonical_args":{"secret":"nope"}}`), &decoded); !errors.Is(err, ErrContainsCredentials) {
		t.Fatalf("Unmarshal credential err = %v, want ErrContainsCredentials", err)
	}
}
