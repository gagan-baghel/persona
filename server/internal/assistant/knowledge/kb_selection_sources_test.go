package knowledge

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
)

// Source overrides through the HTTP API: a document with messages.sources overrides is accepted, stored, read back and reaches
// the engine's resolver; an invalid override is refused with 400 and nothing is stored.
func TestKBSelectionSourcesOverrideRoundTrip(t *testing.T) {
	f, st := newFakeHub(), newKBStore()
	s := kbServiceOn(t, f, st, t.TempDir(), nil)
	want := kb.Defaults()
	want.Messages.Sources = map[string]map[string]kb.MessageRule{
		"imchat": {
			kb.RuleGroup:    {On: false, Days: intPtr(7)},
			kb.RuleMentions: {On: true, IncludeAll: boolPtr(false)},
		},
	}
	put := selectionOf(t, selectionCall(s, "PUT", "/api/v1/kb/selection", selectionJSON(t, want), "full"))
	if put.Messages.Sources["imchat"][kb.RuleGroup].Days == nil || *put.Messages.Sources["imchat"][kb.RuleGroup].Days != 7 {
		t.Fatalf("override did not round-trip: %+v", put.Messages.Sources)
	}
	got := selectionOf(t, selectionCall(s, "GET", "/api/v1/kb/selection", "", "full"))
	if got.Messages.Sources == nil || got.EffectiveMessageRule("imchat", kb.RuleGroup).Days == nil {
		t.Fatalf("GET did not return the sources override: %+v", got.Messages.Sources)
	}
	e := kbEng(t, s)
	sel := e.Selection()
	if r := sel.EffectiveMessageRule("imchat", kb.RuleGroup); r.On || r.Days == nil || *r.Days != 7 {
		t.Fatalf("engine resolver for imchat/group = %+v", r)
	}
	if r := sel.EffectiveMessageRule("otherim", kb.RuleGroup); r.On != false {
		// Defaults has group off; the point is the global rule is untouched by the imchat override.
		t.Fatalf("otherim/group must keep the global default-off rule: %+v", r)
	}
}

func TestKBSelectionSourcesValidationHTTP(t *testing.T) {
	st := newKBStore()
	s := kbServiceOn(t, newFakeHub(), st, t.TempDir(), nil)
	cases := map[string]kb.Selection{
		"bad source key": func() kb.Selection {
			d := kb.Defaults()
			d.Messages.Sources = map[string]map[string]kb.MessageRule{"Bad-Key": {kb.RuleGroup: {On: false}}}
			return d
		}(),
		"unknown rule": func() kb.Selection {
			d := kb.Defaults()
			d.Messages.Sources = map[string]map[string]kb.MessageRule{"imchat": {"nope": {On: true}}}
			return d
		}(),
		"empty rules": func() kb.Selection {
			d := kb.Defaults()
			d.Messages.Sources = map[string]map[string]kb.MessageRule{"imchat": {}}
			return d
		}(),
		"bad days": func() kb.Selection {
			d := kb.Defaults()
			d.Messages.Sources = map[string]map[string]kb.MessageRule{"imchat": {kb.RuleGroup: {On: true, Days: intPtr(99999)}}}
			return d
		}(),
	}
	for name, doc := range cases {
		if w := selectionCall(s, "PUT", "/api/v1/kb/selection", selectionJSON(t, doc), "full"); w.Code != 400 {
			t.Fatalf("%s: HTTP %d %s", name, w.Code, w.Body)
		}
	}
	if ok, _ := st.Setting(context.Background(), SelectionKey, &json.RawMessage{}); ok {
		t.Fatal("a refused sources document was stored")
	}
}

// kbSelectionTidy removes empty per-source maps so a draft that cleared every override serializes canonically.
func TestKBSelectionTidyPrunesEmptySources(t *testing.T) {
	empty := kb.Defaults()
	empty.Messages.Sources = map[string]map[string]kb.MessageRule{
		"imchat": {},
	}
	kbSelectionTidy(&empty)
	if empty.Messages.Sources != nil {
		t.Fatalf("empty sources map survived tidy: %#v", empty.Messages.Sources)
	}
	kept := kb.Defaults()
	kept.Messages.Sources = map[string]map[string]kb.MessageRule{
		"imchat": {kb.RuleGroup: {On: false}},
	}
	kbSelectionTidy(&kept)
	if len(kept.Messages.Sources) != 1 {
		t.Fatalf("non-empty sources map was removed: %#v", kept.Messages.Sources)
	}
}

// History facts share group normalization, bot flags and filing across the importer and checkpoint.
func TestConsentChatFactsUnifiedDomain(t *testing.T) {
	f := kb.HistoryChatFacts("imchat", connectorwire.HistoryChat{ID: "x"})
	if !f.ChatDomain {
		t.Fatal("consent facts must be chat-domain")
	}
	if f.EffectiveKind() != kb.RuleGroup || !f.Selected() {
		t.Fatalf("empty kind consent facts: effective=%q selected=%v", f.EffectiveKind(), f.Selected())
	}
	bot := kb.HistoryChatFacts("imchat", connectorwire.HistoryChat{ID: "b", Kind: "dm", Bot: true, Source: "filed-source"})
	if !bot.Bot || bot.Source != "filed-source" {
		t.Fatalf("bot/filing not carried: %+v", bot)
	}
}

func intPtr(n int) *int    { return &n }
func boolPtr(b bool) *bool { return &b }
