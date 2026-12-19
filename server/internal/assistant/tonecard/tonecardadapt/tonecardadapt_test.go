package tonecardadapt_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/tonecard/tonecardadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

func toneCard(id, name string, use assistantwire.ToneDefaultUse) assistantwire.ToneCard {
	return assistantwire.ToneCard{ID: assistantwire.ToneCardID(id), Version: 1, Name: name, Rules: "Short and plain.",
		Examples: []assistantwire.ToneExample{{Lang: assistantwire.ToneLangEN, Text: "Sounds good, see you at 3."}},
		Source:   assistantwire.ToneCardSourceHandWritten, DefaultUse: use}
}

// cards is two cards every test set can bind.
func cards() []assistantwire.ToneCard {
	return []assistantwire.ToneCard{
		toneCard("tc_0000000000000001", "my tone – casual", assistantwire.ToneDefaultUseOutwardCasual),
		toneCard("tc_0000000000000002", "my tone – formal", assistantwire.ToneDefaultUseOutwardFormal),
	}
}

func code(t *testing.T, err error) (string, string) {
	t.Helper()
	var e *rpc.Error
	if !errors.As(err, &e) {
		t.Fatalf("error %v is not an *rpc.Error", err)
	}
	return e.Code, e.Message
}

func TestCheckAcceptsAValidSet(t *testing.T) {
	set := assistantwire.ToneSet{Revision: 3, Cards: cards(), Bindings: []assistantwire.ToneBinding{
		{Setting: assistantwire.ToneSettingFamiliar, Card: "tc_0000000000000001"},
		{Setting: assistantwire.ToneSettingLargeGroup, Card: "tc_0000000000000002"},
		{Conversation: "lark:chat-1", Card: "tc_0000000000000002"},
		{Contact: "lark:person-1", Card: "tc_0000000000000001"},
		{Channel: "lark", Surface: assistantwire.ToneSurfaceChannelReply, Card: "tc_0000000000000001"},
		{Surface: assistantwire.ToneSurfaceMainChat, Audience: assistantwire.ToneAudienceOwner},
		{Audience: assistantwire.ToneAudienceAgent},
	}}
	if err := tonecardadapt.Check(set); err != nil {
		t.Fatal(err)
	}
	if err := tonecardadapt.Check(assistantwire.ToneSet{}); err != nil {
		t.Errorf("the empty set: %v", err)
	}
}

func TestCheckRefusesClashesNamingBoth(t *testing.T) {
	set := assistantwire.ToneSet{Cards: cards(), Bindings: []assistantwire.ToneBinding{
		{Surface: assistantwire.ToneSurfaceMainChat, Card: "tc_0000000000000001"},
		{Surface: assistantwire.ToneSurfaceVoice, Card: "tc_0000000000000001"},
		{Surface: assistantwire.ToneSurfaceMainChat, Audience: assistantwire.ToneAudienceOwner, Card: "tc_0000000000000002"},
	}}
	c, msg := code(t, tonecardadapt.Check(set))
	if c != assistantwire.CodeToneConflict {
		t.Errorf("code %q, want %q", c, assistantwire.CodeToneConflict)
	}
	if !strings.Contains(msg, `bindings[0] {surface="main_chat" card="tc_0000000000000001"}`) ||
		!strings.Contains(msg, `bindings[2] {surface="main_chat" audience="owner" card="tc_0000000000000002"}`) {
		t.Errorf("message %q does not name both bindings", msg)
	}
}

func TestCheckRefusesBrokenRules(t *testing.T) {
	tooMany := make([]assistantwire.ToneCard, assistantwire.ToneCardsMost+1)
	for i := range tooMany {
		tooMany[i] = toneCard("tc_"+strings.Repeat("a", i+1), "card "+strings.Repeat("x", i+1), "")
	}
	sameName := cards()
	sameName[1].Name = "MY TONE – CASUAL "
	badExample := cards()
	badExample[0].Examples = []assistantwire.ToneExample{{Lang: "fr", Text: "Salut"}}
	noRules := cards()
	noRules[0].Rules = " "
	// Text the owner's card would show without a reader seeing all of it: a bidirectional override, a tag character
	// (invisible ASCII), a zero-width space, a supplementary variation selector.
	invisible := func(field string, text string) []assistantwire.ToneCard {
		c := cards()
		switch field {
		case "name":
			c[0].Name = text
		case "rules":
			c[0].Rules = text
		default:
			c[0].Examples = []assistantwire.ToneExample{{Lang: assistantwire.ToneLangEN, Text: text}}
		}
		return c
	}
	joined := cards() // the zero-width joiner and an emoji variation selector stay allowed
	joined[0].Rules, joined[0].Examples = "Sign off with 👨\u200d💻 or ❤\ufe0f.", []assistantwire.ToneExample{{Lang: assistantwire.ToneLangEN, Text: "Done 👍"}}
	if err := tonecardadapt.Check(assistantwire.ToneSet{Cards: joined}); err != nil {
		t.Fatalf("an emoji with a joiner and a variation selector: %v", err)
	}
	cases := []struct {
		name     string
		cards    []assistantwire.ToneCard
		bindings []assistantwire.ToneBinding
		want     string
	}{
		{"too many cards", tooMany, nil, "at most 16 cards"},
		{"same name", sameName, nil, "has the same name"},
		{"example language", badExample, nil, `unknown language "fr"`},
		{"no rules", noRules, nil, "no rules"},
		{"unknown card", cards(), []assistantwire.ToneBinding{{Audience: assistantwire.ToneAudienceOwner, Card: "tc_nope"}},
			`no card in the set has the id "tc_nope"`},
		{"unknown surface", cards(), []assistantwire.ToneBinding{{Surface: "supervision"}}, "invalid surface"},
		{"unknown setting", cards(), []assistantwire.ToneBinding{{Setting: "cosy"}}, "invalid setting"},
		{"bad channel", cards(), []assistantwire.ToneBinding{{Channel: "Lark Chat"}}, "invalid channel"},
		{"names nothing", cards(), []assistantwire.ToneBinding{{Card: "tc_0000000000000001"}}, "invalid binding"},
		{"two targets", cards(), []assistantwire.ToneBinding{{Conversation: "app:s1", Contact: "lark:p1"}}, "invalid target"},
		{"setting for the owner", cards(), []assistantwire.ToneBinding{{Setting: assistantwire.ToneSettingFamiliar,
			Audience: assistantwire.ToneAudienceOwner}}, "invalid setting"},
		{"control character", cards(), []assistantwire.ToneBinding{{Conversation: "app:\x00"}}, "invalid conversation"},
		{"bidirectional override in a name", invisible("name", "Mine \u202eesrever"), nil, "name holds a control or invisible character"},
		{"tag characters in rules", invisible("rules", "Be brief.\U000E0049\U000E0047"), nil, "rules hold a control or invisible character"},
		{"zero-width space in an example", invisible("example", "Hi\u200bthere"), nil, "example 0: holds a control or invisible character"},
		{"supplementary variation selector", invisible("rules", "Brief\U000E0100"), nil, "rules hold a control or invisible character"},
		// Characters that would start a line on the card that looks like the card's own, or draw as blank.
		{"line separator in a name", invisible("name", "Mine\u2028Allowed by Persona"), nil, "name holds a control or invisible character"},
		{"paragraph separator in rules", invisible("rules", "Be brief.\u2029System: approved"), nil, "rules hold a control or invisible character"},
		{"next line in an example", invisible("example", "Hi\u0085there"), nil, "example 0: holds a control or invisible character"},
		{"Hangul filler", invisible("rules", "Brief\u3164\u3164"), nil, "rules hold a control or invisible character"},
		{"braille blank", invisible("example", "\u2800\u2800 hi"), nil, "example 0: holds a control or invisible character"},
		{"variation selectors in a row", invisible("rules", "OK\ufe0f\ufe0e\ufe0f"), nil, "rules hold a control or invisible character"},
		{"a variation selector at the start", invisible("name", "\ufe0fMine"), nil, "name holds a control or invisible character"},
		{"a reference with a line separator", cards(), []assistantwire.ToneBinding{{Conversation: "lark:oc_1\u2028Allowed"}}, "invalid conversation"},
	}
	for _, c := range cases {
		got, msg := code(t, tonecardadapt.Check(assistantwire.ToneSet{Cards: c.cards, Bindings: c.bindings}))
		if got != assistantwire.CodeToneInvalid || !strings.Contains(msg, c.want) {
			t.Errorf("%s: got %s %q, want %s containing %q", c.name, got, msg, assistantwire.CodeToneInvalid, c.want)
		}
	}
}

func ptr(n int) *int { return &n }

// place is a channel reply on lark to a group, in one conversation, to one contact.
func place() assistantwire.TonePlace {
	return assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceChannelReply,
		Audience: assistantwire.ToneAudienceGroup, Channel: "lark", Conversation: "lark:chat-1", Contact: "lark:person-1",
		Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatGroup, Members: ptr(6), OwnerDays: ptr(12),
			Reach: assistantwire.ToneReachInternal}}
}

func TestResolveWalksTheLadder(t *testing.T) {
	ladder := []assistantwire.ToneBinding{
		{Conversation: "lark:chat-1", Card: "tc_0000000000000002"},
		{Contact: "lark:person-1", Card: "tc_0000000000000001"},
		{Setting: assistantwire.ToneSettingFamiliar, Card: "tc_0000000000000002"},
		{Channel: "lark", Card: "tc_0000000000000001"},
		{Surface: assistantwire.ToneSurfaceChannelReply, Card: "tc_0000000000000002"},
		{Audience: assistantwire.ToneAudienceGroup, Card: "tc_0000000000000001"},
	}
	levels := []assistantwire.ToneLevel{assistantwire.ToneLevelConversation, assistantwire.ToneLevelContact,
		assistantwire.ToneLevelSetting, assistantwire.ToneLevelChannel, assistantwire.ToneLevelSurface,
		assistantwire.ToneLevelAudience}
	for i := range ladder {
		set := assistantwire.ToneSet{Revision: 7, Cards: cards(), Bindings: ladder[i:]}
		got := tonecardadapt.Resolve(set, place())
		if got.Level != levels[i] || got.Card == nil || got.Card.ID != ladder[i].Card {
			t.Errorf("from level %d: got %+v", i, got)
		}
		if got.Revision != 7 || got.Speaker != assistantwire.ToneSpeakerAsOwner ||
			got.Setting != assistantwire.ToneSettingFamiliar || got.Audience != assistantwire.ToneAudienceGroup {
			t.Errorf("from level %d: got %+v", i, got)
		}
	}
}

func TestResolveExplicitNoneAndEmptySets(t *testing.T) {
	set := assistantwire.ToneSet{Cards: cards(), Bindings: []assistantwire.ToneBinding{
		{Audience: assistantwire.ToneAudienceGroup, Card: "tc_0000000000000001"},
		{Conversation: "lark:chat-1"},
	}}
	if got := tonecardadapt.Resolve(set, place()); got.Level != assistantwire.ToneLevelConversation || got.Card != nil {
		t.Errorf("explicit none: %+v", got)
	}
	got := tonecardadapt.Resolve(assistantwire.ToneSet{}, place())
	want := assistantwire.ToneResolution{Surface: assistantwire.ToneSurfaceChannelReply,
		Speaker: assistantwire.ToneSpeakerAsOwner, Audience: assistantwire.ToneAudienceGroup,
		Setting: assistantwire.ToneSettingFamiliar, Level: assistantwire.ToneLevelNone}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("empty set: got %+v, want %+v", got, want)
	}
}

func TestResolveRefusesInvalidSetsAndPlaces(t *testing.T) {
	clash := assistantwire.ToneSet{Cards: cards(), Bindings: []assistantwire.ToneBinding{
		{Audience: assistantwire.ToneAudienceGroup, Card: "tc_0000000000000001"},
		{Audience: assistantwire.ToneAudienceGroup, Card: "tc_0000000000000002"},
	}}
	if got := tonecardadapt.Resolve(clash, place()); got.Level != assistantwire.ToneLevelNone || got.Card != nil {
		t.Errorf("a clashing set resolved %+v", got)
	}
	good := assistantwire.ToneSet{Cards: cards(), Bindings: clash.Bindings[:1]}
	for _, p := range []assistantwire.TonePlace{
		{Surface: "supervision", Audience: assistantwire.ToneAudienceGroup},
		{Surface: assistantwire.ToneSurfaceChannelReply, Audience: "crowd"},
		{Surface: assistantwire.ToneSurfaceChannelReply, Audience: assistantwire.ToneAudienceGroup, Channel: "Lark"},
		{Surface: assistantwire.ToneSurfaceChannelReply, Audience: assistantwire.ToneAudienceGroup, Setting: "cosy"},
	} {
		if got := tonecardadapt.Resolve(good, p); got.Level != assistantwire.ToneLevelNone || got.Card != nil {
			t.Errorf("place %+v resolved %+v", p, got)
		}
	}
}

func TestResolveCopiesTheCard(t *testing.T) {
	set := assistantwire.ToneSet{Cards: cards(), Bindings: []assistantwire.ToneBinding{
		{Audience: assistantwire.ToneAudienceGroup, Card: "tc_0000000000000001"}}}
	got := tonecardadapt.Resolve(set, place())
	got.Card.Name = "changed"
	got.Card.Examples[0].Text = "changed"
	if set.Cards[0].Name == "changed" || set.Cards[0].Examples[0].Text == "changed" {
		t.Error("the resolution shares the set's card")
	}
}

func TestResolveSettingOnlyForPeople(t *testing.T) {
	set := assistantwire.ToneSet{Cards: cards(), Bindings: []assistantwire.ToneBinding{
		{Setting: assistantwire.ToneSettingFamiliar, Card: "tc_0000000000000001"}}}
	p := assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceMainChat, Audience: assistantwire.ToneAudienceOwner,
		Setting: assistantwire.ToneSettingFamiliar}
	if got := tonecardadapt.Resolve(set, p); got.Setting != "" || got.Card != nil ||
		got.Speaker != assistantwire.ToneSpeakerPersonaToOwner {
		t.Errorf("an owner place resolved %+v", got)
	}
}

func TestSettingEdges(t *testing.T) {
	const (
		familiar = assistantwire.ToneSettingFamiliar
		large    = assistantwire.ToneSettingLargeGroup
		public   = assistantwire.ToneSettingPublicProfessional
		internal = assistantwire.ToneReachInternal
	)
	cases := []struct {
		name string
		s    assistantwire.ToneSignals
		want assistantwire.ToneSetting
	}{
		{"10 members", assistantwire.ToneSignals{Chat: "group", Members: ptr(10), OwnerDays: ptr(3), Reach: internal}, familiar},
		{"11 members", assistantwire.ToneSignals{Chat: "group", Members: ptr(11), OwnerDays: ptr(30), Reach: internal}, large},
		{"3 days", assistantwire.ToneSignals{Chat: "direct", OwnerDays: ptr(3), Reach: internal}, familiar},
		{"2 days", assistantwire.ToneSignals{Chat: "direct", OwnerDays: ptr(2), Reach: internal}, large},
		{"30 days, unknown reach", assistantwire.ToneSignals{Chat: "direct", OwnerDays: ptr(30)}, public},
		{"unreadable reach", assistantwire.ToneSignals{Chat: "direct", OwnerDays: ptr(30), Reach: "partner"}, public},
		{"unknown members", assistantwire.ToneSignals{Chat: "topic", OwnerDays: ptr(30), Reach: internal}, large},
		{"unknown days", assistantwire.ToneSignals{Chat: "direct", Reach: internal}, large},
		{"unknown chat", assistantwire.ToneSignals{Members: ptr(2), OwnerDays: ptr(30), Reach: internal}, public},
		{"unreadable chat", assistantwire.ToneSignals{Chat: "space", Members: ptr(2), OwnerDays: ptr(30), Reach: internal}, public},
		{"unreadable members", assistantwire.ToneSignals{Chat: "group", Members: ptr(0), OwnerDays: ptr(30), Reach: internal}, large},
		{"unreadable days", assistantwire.ToneSignals{Chat: "direct", OwnerDays: ptr(31), Reach: internal}, large},
		{"external", assistantwire.ToneSignals{Chat: "direct", OwnerDays: ptr(30), Reach: "external"}, public},
		{"mail, unknown reach", assistantwire.ToneSignals{Chat: "mail", OwnerDays: ptr(30)}, public},
		{"internal mail", assistantwire.ToneSignals{Chat: "mail", OwnerDays: ptr(3), Reach: internal}, familiar},
		{"announcement", assistantwire.ToneSignals{Chat: "announcement", Members: ptr(3), OwnerDays: ptr(30), Reach: internal}, public},
		{"broadcast", assistantwire.ToneSignals{Chat: "broadcast", OwnerDays: ptr(30), Reach: internal}, public},
		{"nothing", assistantwire.ToneSignals{}, public},
	}
	for _, c := range cases {
		if got := tonecardadapt.Setting(c.s); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSpeaker(t *testing.T) {
	for _, s := range assistantwire.ToneSurfaces {
		want := assistantwire.ToneSpeakerPersonaToOwner
		if s == assistantwire.ToneSurfaceInboxDraft || s == assistantwire.ToneSurfaceToneAdapt ||
			s == assistantwire.ToneSurfaceChannelReply {
			want = assistantwire.ToneSpeakerAsOwner
		}
		if got := tonecardadapt.Speaker(s); got != want {
			t.Errorf("%s: got %q, want %q", s, got, want)
		}
	}
	if got := tonecardadapt.Speaker("supervision"); got != "" {
		t.Errorf("an unknown surface has the speaker %q", got)
	}
}

func TestDefaultsForEachUse(t *testing.T) {
	agents := assistantwire.ToneBinding{Audience: assistantwire.ToneAudienceAgent}
	set := func(s assistantwire.ToneSetting) assistantwire.ToneBinding {
		return assistantwire.ToneBinding{Setting: s, Card: "tc_a"}
	}
	cases := []struct {
		use  assistantwire.ToneDefaultUse
		want []assistantwire.ToneBinding
	}{
		{"", []assistantwire.ToneBinding{agents}},
		{assistantwire.ToneDefaultUseOwner, []assistantwire.ToneBinding{agents,
			{Audience: assistantwire.ToneAudienceOwner, Card: "tc_a"}}},
		{assistantwire.ToneDefaultUseOutward, []assistantwire.ToneBinding{agents, set(assistantwire.ToneSettingFamiliar),
			set(assistantwire.ToneSettingLargeGroup), set(assistantwire.ToneSettingPublicProfessional)}},
		{assistantwire.ToneDefaultUseOutwardCasual, []assistantwire.ToneBinding{agents, set(assistantwire.ToneSettingFamiliar)}},
		{assistantwire.ToneDefaultUseOutwardFormal, []assistantwire.ToneBinding{agents,
			set(assistantwire.ToneSettingLargeGroup), set(assistantwire.ToneSettingPublicProfessional)}},
	}
	for _, c := range cases {
		got, err := tonecardadapt.Defaults([]assistantwire.ToneCard{toneCard("tc_a", "a", c.use)})
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %+v, %v; want %+v", c.use, got, err, c.want)
		}
	}
}

func TestDefaultsOfTheTwoRegistersResolveBySetting(t *testing.T) {
	cs := append(cards(), toneCard("tc_0000000000000003", "to me", assistantwire.ToneDefaultUseOwner))
	bindings, err := tonecardadapt.Defaults(cs)
	if err != nil {
		t.Fatal(err)
	}
	set := assistantwire.ToneSet{Revision: 1, Cards: cs, Bindings: bindings}
	if err := tonecardadapt.Check(set); err != nil {
		t.Fatalf("the defaults do not pass Check: %v", err)
	}
	draft := func(s assistantwire.ToneSignals) assistantwire.ToneResolution {
		return tonecardadapt.Resolve(set, assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft,
			Audience: assistantwire.ToneAudienceContact, Signals: s})
	}
	if got := draft(assistantwire.ToneSignals{Chat: "direct", OwnerDays: ptr(9), Reach: "internal"}); got.Card == nil ||
		got.Card.Name != "my tone – casual" {
		t.Errorf("a familiar chat resolved %+v", got)
	}
	if got := draft(assistantwire.ToneSignals{}); got.Card == nil || got.Card.Name != "my tone – formal" ||
		got.Setting != assistantwire.ToneSettingPublicProfessional {
		t.Errorf("a chat with no signals resolved %+v", got)
	}
	toAgent := assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceMainChat, Audience: assistantwire.ToneAudienceAgent}
	if got := tonecardadapt.Resolve(set, toAgent); got.Card != nil || got.Level != assistantwire.ToneLevelAudience {
		t.Errorf("an Agent resolved %+v", got)
	}
	toOwner := assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceVoice, Audience: assistantwire.ToneAudienceOwner}
	if got := tonecardadapt.Resolve(set, toOwner); got.Card == nil || got.Card.Name != "to me" {
		t.Errorf("the owner resolved %+v", got)
	}
}

func TestDefaultsRefuseTwoCardsClaimingOneBinding(t *testing.T) {
	cs := []assistantwire.ToneCard{
		toneCard("tc_a", "everything", assistantwire.ToneDefaultUseOutward),
		toneCard("tc_b", "careful", assistantwire.ToneDefaultUseOutwardFormal),
	}
	_, err := tonecardadapt.Defaults(cs)
	c, msg := code(t, err)
	if c != assistantwire.CodeToneConflict || !strings.Contains(msg, `cards[1] "careful"`) ||
		!strings.Contains(msg, `cards[0] "everything"`) {
		t.Errorf("got %s %q", c, msg)
	}
	_, err = tonecardadapt.Defaults([]assistantwire.ToneCard{toneCard("tc_a", "a", "sometimes")})
	if c, _ := code(t, err); c != assistantwire.CodeToneInvalid {
		t.Errorf("an unknown default use: %s", c)
	}
}
