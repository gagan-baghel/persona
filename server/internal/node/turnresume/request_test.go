package turnresume

import (
	"context"
	"encoding/json"
	"testing"
)

func TestDecodeValidatesFence(t *testing.T) {
	raw := json.RawMessage(`{"owner_client_msg_id":"o1","answer_again_after":"r12#0","checkpoint_seq":12,"claim_token":"tok"}`)
	r, err := Decode(raw, "sess", "")
	if err != nil {
		t.Fatal(err)
	}
	if !r.Valid() || r.OwnerID() != "o1" || r.After() != "r12#0" || r.Checkpoint() != 12 || r.ClaimToken() != "tok" {
		t.Fatalf("decoded fence %+v", r)
	}
	if _, err := Decode(raw, "", ""); err == nil {
		t.Fatal("empty session must be rejected")
	}
	if _, err := Decode(raw, "sess", "new"); err == nil {
		t.Fatal("new session must be rejected")
	}
	bad := json.RawMessage(`{"owner_client_msg_id":"","answer_again_after":"a","checkpoint_seq":1,"claim_token":"t"}`)
	if _, err := Decode(bad, "sess", ""); err == nil {
		t.Fatal("missing owner must be rejected")
	}
}

func TestContextRoundTrip(t *testing.T) {
	ctx := With(context.Background(), &Request{ownerID: "o"})
	if From(ctx).OwnerID() != "o" {
		t.Fatal("request not carried by context")
	}
	if From(context.Background()) != nil {
		t.Fatal("missing request must be nil")
	}
}

func TestClaudeToolArgsDisableEveryTool(t *testing.T) {
	want := []string{"--mcp-config", `{"mcpServers":{}}`, "--strict-mcp-config", "--tools", "", "--disallowedTools", "*"}
	if got := ClaudeToolArgs(); len(got) != len(want) {
		t.Fatalf("args=%v want %v", got, want)
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("args[%d]=%q want %q", i, got[i], want[i])
			}
		}
	}
}
