package models

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// The persona_settings document view reports the effective defaults the task requires.
func TestTerminalCooldownSettingsDocumentDefaults(t *testing.T) {
	f := newFakeHub().withMachine()
	c := newServiceOn(t, f, newMemStoreL3())
	raw, err := c.TerminalCooldownDocument(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Cooldown string `json:"cooldown"`
		Enabled  bool   `json:"enabled"`
		Match    string `json:"match"`
		Notify   bool   `json:"notify"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got.Cooldown != "15m0s" || !got.Enabled || got.Match != "strict" || !got.Notify {
		t.Fatalf("default document = %+v, want 15m0s true strict true", got)
	}
}

// Prepare validates with the same bounds as the HTTP route, detects semantically identical edits, and its apply
// persists and refreshes the resolved config.
func TestTerminalCooldownSettingsPrepareApply(t *testing.T) {
	f := newFakeHub().withMachine()
	c := newServiceOn(t, f, newMemStoreL3())
	ctx := context.Background()

	for _, bad := range []string{
		``,
		`{"cooldown":"nope"}`,
		`{"cooldown":"10s"}`,
		`{"cooldown":"3h"}`,
		`{"match":"explode"}`,
		`{"unknown":1}`,
	} {
		if _, err := c.PrepareTerminalCooldown(ctx, json.RawMessage(bad)); err == nil {
			t.Fatalf("Prepare(%q) accepted invalid document", bad)
		}
	}

	same, err := c.PrepareTerminalCooldown(ctx, json.RawMessage(`{"enabled":true,"match":"strict","notify":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if same == nil || !same.Unchanged() || same.apply != nil {
		t.Fatalf("default-equal document = %+v, want unchanged without apply", same)
	}

	change, err := c.PrepareTerminalCooldown(ctx, json.RawMessage(`{"enabled":false,"match":"broad","notify":false,"cooldown":"30m"}`))
	if err != nil {
		t.Fatal(err)
	}
	if change == nil || change.Unchanged() || change.apply == nil || change.cardText == nil {
		t.Fatalf("valid change incomplete: %+v", change)
	}
	if card := change.CardText("en"); !strings.Contains(card, "enabled") {
		t.Fatalf("card text = %q", card)
	}
	if _, err := change.Apply(ctx); err != nil {
		t.Fatalf("apply: %v", err)
	}
	raw, err := c.TerminalCooldownDocument(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Cooldown string `json:"cooldown"`
		Enabled  bool   `json:"enabled"`
		Match    string `json:"match"`
		Notify   bool   `json:"notify"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got.Cooldown != "30m0s" || got.Enabled || got.Match != "broad" || got.Notify {
		t.Fatalf("after apply document = %+v, want 30m0s false broad false", got)
	}

	// A partial edit keeps the choices the previous apply stored.
	partial, err := c.PrepareTerminalCooldown(ctx, json.RawMessage(`{"match":"strict"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := partial.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	raw, _ = c.TerminalCooldownDocument(ctx)
	_ = json.Unmarshal([]byte(raw), &got)
	if got.Cooldown != "30m0s" || got.Enabled || got.Match != "strict" || got.Notify {
		t.Fatalf("partial merge lost stored fields: %+v", got)
	}
}

// A nil store fails closed for a write preparation instead of panicking.
func TestTerminalCooldownSettingsPrepareStoreless(t *testing.T) {
	f := newFakeHub().withMachine()
	c := newServiceOn(t, f, nil)
	if _, err := c.PrepareTerminalCooldown(context.Background(), json.RawMessage(`{"enabled":false}`)); err == nil {
		t.Fatal("storeless prepare succeeded, want an error")
	}
}
