package tonecards_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/ownerstyle"
	"github.com/nwverse/persona/server/internal/assistant/tonecards"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A public mention resolves as the owner at channel_reply: with no source marked internal nothing says the chat stays
// inside the owner's organisation, so every shape derives public_professional (never familiar or large_group), Lark's family folds to lark, a binding
// for the chat wins, and a private turn or an owner-only card never gives a block. The card in the block comes with it,
// id and version, for the turn to keep for its answer's ledger rows; no block, no card.
func TestMentionBlockPlaces(t *testing.T) {
	ctx := context.Background()
	defaults := []assistantwire.ToneBinding{
		{Audience: assistantwire.ToneAudienceOwner, Card: "tc_00000000000000a1"},
		{Setting: assistantwire.ToneSettingFamiliar, Card: "tc_00000000000000a1"},
		{Setting: assistantwire.ToneSettingLargeGroup, Card: "tc_00000000000000a2"},
		{Setting: assistantwire.ToneSettingPublicProfessional, Card: "tc_00000000000000a3"},
	}
	c := sessionComponent(defaults...)
	for _, tc := range []struct {
		name                string
		public              bool
		channel, kind, chat string
		want                string // the rules the block carries, "" for no block
	}{
		{"private turn", false, "examplechat", "group", "oc_1", ""},
		{"direct chat", true, "examplechat", "direct", "oc_1", pushRules},
		{"group chat", true, "examplechat", "group", "oc_1", pushRules},
		{"topic chat", true, "examplechat", " topic ", "oc_1", pushRules},
		{"chat not named", true, "examplechat", "", "oc_1", pushRules},
		{"chat shape unknown", true, "examplechat", "announcement-ish", "", pushRules},
	} {
		got, card := c.MentionBlock(ctx, tc.public, tc.channel, tc.kind, tc.chat, 0)
		switch {
		case tc.want == "" && (got != "" || card != proto.ToneCardRef{}):
			t.Errorf("%s: block %q, card %+v", tc.name, got, card)
		case tc.want != "" && card != proto.ToneCardRef{ID: "tc_00000000000000a3", Version: 1}:
			t.Errorf("%s: card %+v, want the one in the block", tc.name, card)
		case tc.want != "" && (!strings.Contains(got, tc.want) || strings.Contains(got, ownerRules)):
			t.Errorf("%s: block %q, want the card with %q", tc.name, got, tc.want)
		case tc.want != "" && !strings.Contains(got, "in first person"):
			t.Errorf("%s: not written as the owner: %q", tc.name, got)
		}
	}

	// Lark's family is one channel, and a binding for the one chat beats it (no setting binding, which would beat a
	// channel's).
	c = sessionComponent(assistantwire.ToneBinding{Audience: assistantwire.ToneAudienceOwner, Card: "tc_00000000000000a1"},
		assistantwire.ToneBinding{Surface: assistantwire.ToneSurfaceChannelReply, Channel: "lark", Card: "tc_00000000000000a4"},
		assistantwire.ToneBinding{Conversation: "lark:oc_9", Card: "tc_00000000000000a1"})
	if got, card := c.MentionBlock(ctx, true, "larkx", "group", "oc_1", 0); card != (proto.ToneCardRef{ID: "tc_00000000000000a4", Version: 1}) || !strings.Contains(got, larkRules) {
		t.Errorf("larkx is not lark: %q", got)
	}
	if got, card := c.MentionBlock(ctx, true, "larkx", "group", "oc_9", 0); card != (proto.ToneCardRef{ID: "tc_00000000000000a1", Version: 1}) || !strings.Contains(got, ownerRules) {
		t.Errorf("the chat's own binding lost: %q", got)
	}
	// A chat id a binding cannot name leaves the conversation out; the place still resolves.
	if got, _ := c.MentionBlock(ctx, true, "larkx", "group", "oc\x00"+strings.Repeat("x", 300), 0); !strings.Contains(got, larkRules) {
		t.Errorf("an unnameable chat lost the channel's card: %q", got)
	}

	// Only the owner's card stored: a mention speaks as the owner to others, so it gets none.
	c = sessionComponent(assistantwire.ToneBinding{Audience: assistantwire.ToneAudienceOwner, Card: "tc_00000000000000a1"})
	if got, card := c.MentionBlock(ctx, true, "examplechat", "direct", "oc_1", 0); got != "" || card.ID != "" {
		t.Errorf("the owner's card reached a mention: %q", got)
	}
	// No binding: nothing, so the mention's message stays as it was.
	if got, _ := sessionComponent().MentionBlock(ctx, true, "examplechat", "direct", "oc_1", 0); got != "" {
		t.Errorf("a block with no binding: %q", got)
	}
}

// fakeChats is what the component reads of a chat: the sources the owner marked internal, and the days the owner wrote
// in each chat (a chat missing from days is unknown), noting every chat whose days were read and the sources asked.
type fakeChats struct {
	internal []string
	days     map[string]int
	mu       sync.Mutex
	asked    []string
}

func (f *fakeChats) InternalSources(context.Context) []string { return f.internal }

func (f *fakeChats) OwnerDays(_ context.Context, sources []string, chat string, shape assistantwire.ToneChatShape) *int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, strings.Join(sources, ",")+" "+chat+" "+string(shape))
	if d, ok := f.days[chat]; ok {
		return &d
	}
	return nil
}

// The owner marked lark and larksync internal and bound the familiar setting to the casual card, the large group and
// public or professional settings to the formal one. A mention then picks its card by setting as an Inbox draft does: a
// private chat and a small group the owner writes in often are familiar (casual), a large group is large_group and a
// chat nothing is known of public_professional (formal). The owner's days are read only for a chat they could make
// familiar, and whatever is not known keeps the more formal setting.
func TestMentionBlockPicksTheCardBySetting(t *testing.T) {
	ctx := context.Background()
	chats := func() *fakeChats {
		return &fakeChats{internal: []string{"lark", "larksync"}, days: map[string]int{"oc_dm": 6, "oc_team": 4, "oc_all": 20,
			"oc_rare": 2, "oc_topic": 30, "oc_x": 30}}
	}
	card := func(id, name, rules string) assistantwire.ToneCard {
		return assistantwire.ToneCard{ID: assistantwire.ToneCardID(id), Version: 1, Name: name, Rules: rules,
			Source: assistantwire.ToneCardSourceHandWritten}
	}
	const casual, formal = "CASUAL-SENTINEL", "FORMAL-SENTINEL"
	owners := assistantwire.ToneSet{Revision: 1, Cards: []assistantwire.ToneCard{card("tc_00000000000000a1", "mine", ownerRules),
		card("tc_00000000000000c1", "my tone - casual", casual), card("tc_00000000000000c2", "my tone - formal", formal)},
		Bindings: []assistantwire.ToneBinding{{Audience: assistantwire.ToneAudienceOwner, Card: "tc_00000000000000a1"},
			{Setting: assistantwire.ToneSettingFamiliar, Card: "tc_00000000000000c1"},
			{Setting: assistantwire.ToneSettingLargeGroup, Card: "tc_00000000000000c2"},
			{Setting: assistantwire.ToneSettingPublicProfessional, Card: "tc_00000000000000c2"}}}
	// One card per setting, so the card names the setting the place derived.
	bySetting := map[assistantwire.ToneCardID]assistantwire.ToneSetting{"tc_00000000000000a1": assistantwire.ToneSettingFamiliar,
		"tc_00000000000000a2": assistantwire.ToneSettingLargeGroup, "tc_00000000000000a3": assistantwire.ToneSettingPublicProfessional}
	settings := []assistantwire.ToneBinding{{Setting: assistantwire.ToneSettingFamiliar, Card: "tc_00000000000000a1"},
		{Setting: assistantwire.ToneSettingLargeGroup, Card: "tc_00000000000000a2"},
		{Setting: assistantwire.ToneSettingPublicProfessional, Card: "tc_00000000000000a3"}}
	for _, tc := range []struct {
		name                string
		channel, kind, chat string
		members             int
		setting             assistantwire.ToneSetting
		rules               string // the card the owner's bindings give
		days                bool   // the owner's days were read
	}{
		{"private chat", "larkx", "direct", "oc_dm", 0, assistantwire.ToneSettingFamiliar, casual, true},
		{"small group the owner talks in often", "larkx", "group", "oc_team", 6, assistantwire.ToneSettingFamiliar, casual, true},
		{"large group", "larkx", "group", "oc_all", 40, assistantwire.ToneSettingLargeGroup, formal, false},
		{"unknown chat", "larkx", "", "oc_x", 0, assistantwire.ToneSettingPublicProfessional, formal, false},
		{"private chat the owner rarely writes in", "larkx", "direct", "oc_rare", 0, assistantwire.ToneSettingLargeGroup, formal, true},
		{"private chat whose days cannot be read", "larkx", "direct", "oc_none", 0, assistantwire.ToneSettingLargeGroup, formal, true},
		{"topic of unknown size", "larkx", "topic", "oc_topic", 0, assistantwire.ToneSettingLargeGroup, formal, false},
		{"private chat on a source not marked internal", "examplechat", "direct", "oc_dm", 0, assistantwire.ToneSettingPublicProfessional, formal, false},
	} {
		f := chats()
		got, ref := tonecards.New(sessionHost{&sessionSets{set: owners}}).SetChats(f).MentionBlock(ctx, true, tc.channel, tc.kind, tc.chat, tc.members)
		want := map[string]proto.ToneCardID{casual: "tc_00000000000000c1", formal: "tc_00000000000000c2"}[tc.rules]
		if !strings.Contains(got, tc.rules) || ref != (proto.ToneCardRef{ID: want, Version: 1}) || !strings.Contains(got, "in first person") {
			t.Errorf("%s: card %+v, block %q, want the card with %q", tc.name, ref, got, tc.rules)
		}
		// The days are read under the channel's own id and its family's: larkx's own archive and Lark's connectors.
		if asked := slices.Equal(f.asked, []string{tc.channel + ",lark " + tc.chat + " " + tc.kind}); asked != tc.days || !tc.days && len(f.asked) > 0 {
			t.Errorf("%s: days read for %q", tc.name, f.asked)
		}
		_, ref = sessionComponent(settings...).SetChats(chats()).MentionBlock(ctx, true, tc.channel, tc.kind, tc.chat, tc.members)
		if bySetting[assistantwire.ToneCardID(ref.ID)] != tc.setting {
			t.Errorf("%s: setting %q, want %q", tc.name, bySetting[assistantwire.ToneCardID(ref.ID)], tc.setting)
		}
	}
}

// Every place resolves with the owner's internal sources, so an Inbox draft, a tone rewrite and an extension's
// style.resolve read them as a mention does: an unknown reach on a channel the owner marked internal becomes internal
// (Lark's family folds to lark), while a reach the caller said, a given setting, another channel and a place for the
// owner stay as they were. Without Chats nothing changes.
func TestResolveReadsTheOwnersInternalSources(t *testing.T) {
	ctx := context.Background()
	settings := []assistantwire.ToneBinding{{Setting: assistantwire.ToneSettingFamiliar, Card: "tc_00000000000000a1"},
		{Setting: assistantwire.ToneSettingLargeGroup, Card: "tc_00000000000000a2"},
		{Setting: assistantwire.ToneSettingPublicProfessional, Card: "tc_00000000000000a3"}}
	withDays := func(p assistantwire.TonePlace, days int) assistantwire.TonePlace {
		p.Signals.OwnerDays = &days
		return p
	}
	dm := ownerstyle.Target{Source: "larksync", Conversation: "oc_1", ContactID: "ou_1", IsDirect: true, Chat: assistantwire.ToneChatDirect}
	rewrite := dm
	rewrite.Surface = assistantwire.ToneSurfaceToneAdapt
	external := withDays(ownerstyle.TonePlace(dm), 9)
	external.Signals.Reach = assistantwire.ToneReachExternal
	given := withDays(ownerstyle.TonePlace(dm), 9)
	given.Setting = assistantwire.ToneSettingLargeGroup
	mail := ownerstyle.Target{Source: "mail", Conversation: "acc-bob@other.example", ContactID: "bob@other.example", IsDirect: true,
		Chat: assistantwire.ToneChatMail, Account: "me@corp.example"}
	for _, tc := range []struct {
		name          string
		place         assistantwire.TonePlace
		without, with assistantwire.ToneSetting
	}{
		{"inbox draft", withDays(ownerstyle.TonePlace(dm), 5), assistantwire.ToneSettingPublicProfessional, assistantwire.ToneSettingFamiliar},
		{"tone rewrite", withDays(ownerstyle.TonePlace(rewrite), 5), assistantwire.ToneSettingPublicProfessional, assistantwire.ToneSettingFamiliar},
		{"group of unknown size", withDays(ownerstyle.TonePlace(ownerstyle.Target{Source: "lark", Conversation: "oc_2", Chat: assistantwire.ToneChatGroup}), 9),
			assistantwire.ToneSettingPublicProfessional, assistantwire.ToneSettingLargeGroup},
		{"external chat", external, assistantwire.ToneSettingPublicProfessional, assistantwire.ToneSettingPublicProfessional},
		{"given setting", given, assistantwire.ToneSettingLargeGroup, assistantwire.ToneSettingLargeGroup},
		{"mail not marked internal", withDays(ownerstyle.TonePlace(mail), 9), assistantwire.ToneSettingPublicProfessional, assistantwire.ToneSettingPublicProfessional},
		{"owner", assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceMainChat, Audience: assistantwire.ToneAudienceOwner, Channel: "lark"}, "", ""},
	} {
		plain := sessionComponent(settings...)
		read := sessionComponent(settings...).SetChats(&fakeChats{internal: []string{"lark", "larksync"}})
		if got := plain.Resolve(ctx, tc.place).Setting; got != tc.without {
			t.Errorf("%s without internal sources: %q, want %q", tc.name, got, tc.without)
		}
		if got := read.Resolve(ctx, tc.place).Setting; got != tc.with {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.with)
		}
		params, _ := json.Marshal(tc.place)
		if out, _, err := read.Request(ctx, assistantwire.MethodStyleResolve, params); err != nil || out.(assistantwire.ToneResolution).Setting != tc.with {
			t.Errorf("%s through style.resolve: %+v, %v", tc.name, out, err)
		}
	}
}
