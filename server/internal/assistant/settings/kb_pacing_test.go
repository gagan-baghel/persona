package settings

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
)

const kbPacingDefaults = `{"chat_min_interval":"3h0m0s","chat_min_lines":50,"project_cooldown":"4h0m0s","distill_cooldown":"6h0m0s","merge_batch":20,"merge_wait":"12h0m0s"}`

// assistant.kb_rewrite_pacing reads as its defaults until set; a set stores the whole document (fields left out at
// their defaults), which the knowledge base reads back; an invalid document is refused; the same pacing again is a no-op.
func TestKBRewritePacingSetting(t *testing.T) {
	if KBRewritePacingKey != kb.PacingSettingKey {
		t.Fatalf("the catalog's key %q is not the one the knowledge base reads, %q", KBRewritePacingKey, kb.PacingSettingKey)
	}
	ctx := context.Background()
	store := &platformtest.MemStore{}
	get := KBRewritePacingGet(func() platform.Store { return store })
	if got, err := get(ctx); err != nil || got != kbPacingDefaults {
		t.Fatalf("get before any set = %s, %v; want the defaults", got, err)
	}
	if got, err := KBRewritePacing(ctx, nil); err != nil || got != kbPacingDefaults {
		t.Fatalf("get without a database = %s, %v", got, err)
	}
	summary, card, apply, err := SetKBRewritePacing(ctx, json.RawMessage(`{"merge_batch":20}`), store)
	if err != nil || card != nil || apply != nil || !strings.Contains(summary, "unchanged") {
		t.Fatalf("setting the defaults: summary %q, card %v, err %v; want unchanged", summary, card != nil, err)
	}
	if _, _, _, err := SetKBRewritePacing(ctx, json.RawMessage(`{"project_cooldown":"9d"}`), store); err == nil {
		t.Fatal("an invalid duration was accepted")
	}
	type change struct{ card, applied string }
	set := KBRewritePacingSet(func() platform.Store { return store }, func(summary string, card func(i18n.Lang) string, apply func(context.Context) (string, error), err error) (*change, error) {
		if err != nil || card == nil {
			return nil, err
		}
		applied, err := apply(ctx)
		return &change{card: card(i18n.En), applied: applied}, err
	})
	ch, err := set(ctx, json.RawMessage(`{"project_cooldown":"2h","merge_wait":"0s"}`))
	if err != nil || ch == nil {
		t.Fatalf("set: %v", err)
	}
	if want := "Knowledge base rewrite pacing: project_cooldown: 4h → 2h; merge_wait: 12h → 0s."; !strings.HasPrefix(ch.card, want) {
		t.Fatalf("the card does not say the change in short: %s, want it to start %q", ch.card, want)
	}
	if !strings.Contains(ch.applied, KBRewritePacingKey) {
		t.Fatalf("applied = %q", ch.applied)
	}
	var raw json.RawMessage
	if found, err := store.Setting(ctx, kb.PacingSettingKey, &raw); err != nil || !found {
		t.Fatalf("not stored: %v", err)
	}
	pace, err := kb.ParsePacing(raw)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := kb.ParsePacing([]byte(`{"project_cooldown":"2h","merge_wait":"0s"}`))
	if pace != want {
		t.Fatalf("stored pacing %s does not read back as set", raw)
	}
	if got, _ := get(ctx); !strings.Contains(got, `"project_cooldown":"2h0m0s"`) || !strings.Contains(got, `"chat_min_interval":"3h0m0s"`) {
		t.Fatalf("get after set = %s", got)
	}
}
