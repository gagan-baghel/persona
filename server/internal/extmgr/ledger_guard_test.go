package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/extension"
)

// The write gate's ledger guard: an installed extension granted assistant.entries.write by name, and the assistant's
// word that the conversation is one of the rulebook's writers. Anything else, or any doubt, is no.
func TestLedgerGuardAsksTheAssistantOnlyForAGrantedExtension(t *testing.T) {
	h := newTestManager(t)
	kbExtensionSpec(t, h, "writer-ext", extension.Permissions{Hub: []string{extension.ScopeAssistantEntriesWrite}})
	kbExtensionSpec(t, h, "reader-ext", extension.Permissions{Hub: []string{extension.ScopeAssistantEntriesRead}})

	answer, fail := true, false
	asked := recordAssistant(h, func(a eventAsk) (json.RawMessage, error) {
		if fail {
			return nil, errors.New("assistant offline")
		}
		return json.Marshal(assistantwire.RulebookWriterCheckResult{Allowed: answer})
	})
	const action = "example_rule_upsert"
	check := connector.LetThrough{Kind: connector.ThroughLedger, Ledger: connectorwire.LedgerRulebook, Resource: "shared-rules",
		Conversation: "main-1", Extension: "writer-ext"}
	ctx := context.Background()

	h.opts.Logf = t.Logf
	if !h.ledgerGuard(ctx, action, check) {
		t.Fatal("a granted extension writing for a writer conversation was refused")
	}
	got := asked()
	if len(got) != 1 || got[0].method != assistantwire.MethodRulebookWriterCheck {
		t.Fatalf("asked %+v", got)
	}
	var p assistantwire.RulebookWriterCheckParams
	if err := json.Unmarshal(got[0].params, &p); err != nil || p.Rulebook != "shared-rules" || p.Conversation != "main-1" {
		t.Fatalf("params %s: %v", got[0].params, err)
	}

	answer = false
	if h.ledgerGuard(ctx, action, check) {
		t.Fatal("the assistant said no")
	}
	answer, fail = true, true
	if h.ledgerGuard(ctx, action, check) {
		t.Fatal("no answer must be no")
	}
	fail = false
	before := len(asked())
	for name, c := range map[string]connector.LetThrough{
		"no grant by name":   func() connector.LetThrough { c := check; c.Extension = "reader-ext"; return c }(),
		"unknown extension":  func() connector.LetThrough { c := check; c.Extension = "nobody"; return c }(),
		"another ledger":     func() connector.LetThrough { c := check; c.Ledger = "files"; return c }(),
		"not a ledger write": func() connector.LetThrough { c := check; c.Kind = connector.ThroughBatch; return c }(),
		"no resource":        func() connector.LetThrough { c := check; c.Resource = ""; return c }(),
		"no conversation":    func() connector.LetThrough { c := check; c.Conversation = ""; return c }(),
		"no extension named": func() connector.LetThrough { c := check; c.Extension = ""; return c }(),
	} {
		if h.ledgerGuard(ctx, action, c) {
			t.Errorf("%s: allowed", name)
		}
	}
	if len(asked()) != before {
		t.Fatal("the assistant was asked for a check the manager refuses on its own")
	}
}

func TestSentRowKeepsHowAPolicyLetAWriteThrough(t *testing.T) {
	expires := time.Date(2026, 12, 1, 10, 10, 0, 0, time.UTC)
	for _, tc := range []struct {
		through connector.LetThrough
		want    map[string]any
	}{
		{connector.LetThrough{Kind: connector.ThroughLedger, Ledger: "rulebook", Resource: "shared-rules",
			Conversation: "main-1", Extension: "writer-ext"},
			map[string]any{"kind": "ledger", "ledger": "rulebook", "resource": "shared-rules", "conversation": "main-1", "extension": "writer-ext"}},
		{connector.LetThrough{Kind: connector.ThroughBatch, Resource: "inbox", Conversation: "main-1",
			Card: "ix_1", Expires: expires},
			map[string]any{"kind": "batch", "resource": "inbox", "conversation": "main-1", "interaction_id": "ix_1", "expires_at": "2026-12-01T10:10:00Z"}},
	} {
		row := sentRow(connector.Sent{Connector: "example", Action: "example_rule_upsert", Args: json.RawMessage(`{"book":"x"}`), Through: tc.through}, nil)
		var got map[string]any
		if err := json.Unmarshal(row.LetThrough, &got); err != nil {
			t.Fatal(err)
		}
		if !hasValidSentEventID(got) || len(got) != len(tc.want)+1 {
			t.Fatalf("let_through = %v, want %v plus outbound_event_id", got, tc.want)
		}
		for k, v := range tc.want {
			if got[k] != v {
				t.Fatalf("let_through[%s] = %v, want %v (%v)", k, got[k], v, got)
			}
		}
	}
}
