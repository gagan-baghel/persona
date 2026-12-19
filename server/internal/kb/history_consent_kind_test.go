package kb

import (
	"testing"

	"github.com/nwverse/persona/server/internal/connectorwire"
)

// The history plan's facts use the same unified kind rule as daily ingestion: every plan chat is a
// chat-domain fact, so an empty or source-made-up kind normalizes to group instead of bypassing the selection.
func TestChatFactsUseUnifiedChatDomainKind(t *testing.T) {
	cases := []struct {
		name       string
		chat       connectorwire.HistoryChat
		wantKind   string
		wantSelect bool
	}{
		{"known group", connectorwire.HistoryChat{ID: "g", Kind: "group"}, "group", true},
		{"empty kind normalizes to group", connectorwire.HistoryChat{ID: "u", Kind: ""}, "group", true},
		{"made-up kind normalizes to group", connectorwire.HistoryChat{ID: "x", Kind: "folded-kind"}, "group", true},
		{"synthetic unlisted kind normalizes to group", connectorwire.HistoryChat{ID: "ul", Kind: HistoryUnlisted}, "group", true},
		{"known dm with bot flag keeps dm kind", connectorwire.HistoryChat{ID: "b", Kind: "dm", Bot: true}, "dm", true},
		{"known official", connectorwire.HistoryChat{ID: "o", Kind: "official"}, "official", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := HistoryChatFacts("imchat", tc.chat)
			if !f.ChatDomain {
				t.Fatal("history facts must be chat-domain")
			}
			if f.EffectiveKind() != tc.wantKind {
				t.Fatalf("effective kind = %q, want %q (raw %q)", f.EffectiveKind(), tc.wantKind, f.Kind)
			}
			if f.Selected() != tc.wantSelect {
				t.Fatalf("Selected = %v, want %v", f.Selected(), tc.wantSelect)
			}
			if tc.chat.Bot && !f.Bot {
				t.Fatal("Bot flag was not carried into the selection facts")
			}
		})
	}
}

// An unknown kind in the plan is read exactly like a default-off group: only the personal rules read it; turning
// the group rule on reads it whole. This is the parity the chat-kind rule locks with daily ingestion.
func TestNeedUnknownKindMatchesGroup(t *testing.T) {
	ret := Retention{TextDays: 365, AttachmentDays: 30}
	def := Defaults()
	got := needForListing(&def, ret, "imchat", connectorwire.HistoryChat{ID: "x", Kind: "made-up"})
	if !got.Read || got.Whole || !got.Personal || !got.Mine || !got.Mentions {
		t.Fatalf("default selection on unknown kind: %+v (want personal mine+mentions)", got)
	}

	groupOn := Defaults()
	r := groupOn.Messages.Rules[RuleGroup]
	r.On = true
	groupOn.Messages.Rules[RuleGroup] = r
	whole := needForListing(&groupOn, ret, "imchat", connectorwire.HistoryChat{ID: "x", Kind: ""})
	if !whole.Read || !whole.Whole {
		t.Fatalf("group-on selection on empty kind: %+v (want whole)", whole)
	}

	// With the personal rules off and the group rule off, an unknown-kind chat is not read at all.
	personalOff := Defaults()
	for _, name := range []string{RuleMentions, RuleMine} {
		rr := personalOff.Messages.Rules[name]
		rr.On = false
		personalOff.Messages.Rules[name] = rr
	}
	if none := needForListing(&personalOff, ret, "imchat", connectorwire.HistoryChat{ID: "x", Kind: "weird"}); none.Read {
		t.Fatalf("unknown kind with all matching rules off: %+v (want no read)", none)
	}
}

// Source overrides reach the history plan through the same EffectiveMessageRule resolver: a source override that turns the
// group rule on makes the plan read that source's unknown/empty-kind chats whole, while another source keeps the
// global default.
func TestNeedHonoursSourceOverride(t *testing.T) {
	ret := Retention{TextDays: 365, AttachmentDays: 30}
	sel := Defaults()
	sel.Messages.Sources = map[string]map[string]MessageRule{
		"imchat": {
			RuleGroup: {On: true},
		},
	}
	if err := sel.Validate(); err != nil {
		t.Fatal(err)
	}
	imchat := needForListing(&sel, ret, "imchat", connectorwire.HistoryChat{ID: "g", Kind: "group", Source: "imchat"})
	if !imchat.Whole {
		t.Fatalf("imchat group override should read whole: %+v", imchat)
	}
	other := needForListing(&sel, ret, "otherim", connectorwire.HistoryChat{ID: "g", Kind: "group", Source: "otherim"})
	if other.Whole {
		t.Fatalf("the other source must keep the global group-off personal plan: %+v", other)
	}
	// An override keyed by the filing source applies even when the driver connector id differs.
	filed := needForListing(&sel, ret, "connector", connectorwire.HistoryChat{ID: "g", Kind: "group", Source: "imchat"})
	if !filed.Whole {
		t.Fatalf("filed-as imchat override should apply: %+v", filed)
	}
}

// Bot-rule parity on the history plan: a dm-kind chat with Bot=true is judged by the default-off bot rule for a plain
// message, so the plan is personal-only (the personal rules still read the owner's messages).
func TestNeedBotFlagRoutesToBotRule(t *testing.T) {
	ret := Retention{TextDays: 365, AttachmentDays: 30}
	sel := Defaults()
	got := needForListing(&sel, ret, "imchat", connectorwire.HistoryChat{ID: "b", Kind: "dm", Bot: true})
	if !got.Read || got.Whole {
		t.Fatalf("bot dm under defaults: %+v (want personal, not whole)", got)
	}
}

func needForListing(s *Selection, ret Retention, source string, chat connectorwire.HistoryChat) ReadPlan {
	return historyRules{s, ret}.Need(source, chat)
}
