package ownerstyle

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistant/tonecard/tonecardadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// fakeTone is a tone cards resolver that answers every place with one level and block, and keeps the places asked.
type fakeTone struct {
	mu     sync.Mutex
	level  assistantwire.ToneLevel
	block  string
	places []assistantwire.TonePlace
}

func (f *fakeTone) resolve(_ context.Context, p assistantwire.TonePlace) assistantwire.ToneResolution {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.places = append(f.places, p)
	res := assistantwire.ToneResolution{Surface: p.Surface, Level: f.level, Block: f.block}
	if f.block != "" {
		res.Card = &assistantwire.ToneCard{ID: "tc_00000000000000c1", Version: 3}
	}
	return res
}

// fakeToneCard is the card fakeTone's block carries, as a draft written with it names it.
var fakeToneCard = proto.ToneCardRef{ID: "tc_00000000000000c1", Version: 3}

func (f *fakeTone) asked() []assistantwire.TonePlace {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.places)
}

func lines(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "line " + string(rune('a'+i))
	}
	return out
}

func days(n int) *int { return &n }

// Each position of the owner style chain beats the next: a card bound to the conversation or contact beats the
// samples, three samples beat a card, the knowledge base's style beats a card, a card beats the English skeleton, and
// a privacy refusal or a failed lookup leaves no card. A card comes with its id and version, which a draft written with
// it carries to the ledger; no card, none.
func TestStyleChainPositions(t *testing.T) {
	en := Target{Source: "lark", Conversation: "oc_1", IsDirect: true, Chat: assistantwire.ToneChatDirect, TargetLang: proto.VoiceLintLangEn}
	skeleton := outboundvoice.ENTechnicalSyncSkeleton("")
	cases := []struct {
		name        string
		level       assistantwire.ToneLevel
		block       string
		noResolver  bool
		samples     []string
		failClosed  bool
		profile     string
		blocked     bool
		want        Guidance
		wantSamples bool // the samples were read
	}{
		{name: "conversation card beats samples", level: assistantwire.ToneLevelConversation, block: "CARD", samples: lines(5),
			want: Guidance{Card: "CARD"}},
		{name: "contact card beats samples", level: assistantwire.ToneLevelContact, block: "CARD", samples: lines(5),
			want: Guidance{Card: "CARD"}},
		{name: "samples beat a setting card", level: assistantwire.ToneLevelSetting, block: "CARD", samples: lines(3),
			want: Guidance{Samples: lines(3)}, wantSamples: true},
		{name: "knowledge base style beats a card", level: assistantwire.ToneLevelSurface, block: "CARD", samples: lines(1), profile: "short",
			want: Guidance{Samples: lines(1), Profile: "short"}, wantSamples: true},
		{name: "card with one or two samples", level: assistantwire.ToneLevelChannel, block: "CARD", samples: lines(2),
			want: Guidance{Samples: lines(2), Card: "CARD"}, wantSamples: true},
		{name: "card beats the skeleton", level: assistantwire.ToneLevelAudience, block: "CARD",
			want: Guidance{Card: "CARD"}, wantSamples: true},
		{name: "no card keeps the skeleton", level: assistantwire.ToneLevelNone,
			want: Guidance{Profile: skeleton}, wantSamples: true},
		{name: "no resolver keeps the skeleton", noResolver: true,
			want: Guidance{Profile: skeleton}, wantSamples: true},
		{name: "explicit none on the conversation stops lower cards", level: assistantwire.ToneLevelConversation, samples: lines(1),
			want: Guidance{Samples: lines(1), Profile: skeleton}, wantSamples: true},
		{name: "privacy refusal leaves no card", level: assistantwire.ToneLevelSetting, block: "CARD", blocked: true,
			want: Guidance{}, wantSamples: true},
		{name: "failed lookup leaves no card", level: assistantwire.ToneLevelSetting, block: "CARD", failClosed: true,
			want: Guidance{}, wantSamples: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tone := &fakeTone{level: tc.level, block: tc.block}
			c := &Component{}
			if !tc.noResolver {
				c.SetTone(tone.resolve)
			}
			read := false
			got := c.styleChain(context.Background(), en, c.toneCard(context.Background(), TonePlace(en), true), func() ([]string, *int, bool) {
				read = true
				return tc.samples, days(len(tc.samples)), tc.failClosed
			}, func() (string, bool) { return tc.profile, tc.blocked })
			if !slices.Equal(got.Samples, tc.want.Samples) || got.Profile != tc.want.Profile || got.Card != tc.want.Card ||
				(got.Card != "") != (got.Tone == fakeToneCard) {
				t.Fatalf("guidance = %+v, want %+v", got, tc.want)
			}
			if read != tc.wantSamples {
				t.Fatalf("samples read = %v, want %v", read, tc.wantSamples)
			}
			if got.Empty() != (len(tc.want.Samples) == 0 && tc.want.Profile == "" && tc.want.Card == "") {
				t.Fatalf("Empty() = %v for %+v", got.Empty(), got)
			}
		})
	}
}

// The card at the chain's fourth position is resolved with the days the owner wrote on, which the samples' scan
// counted; the first ask, before the scan, has them unknown.
func TestStyleChainPassesOwnerDays(t *testing.T) {
	tone := &fakeTone{level: assistantwire.ToneLevelSetting, block: "CARD"}
	c := (&Component{}).SetTone(tone.resolve)
	target := Target{Source: "mail", Conversation: "acc-bob@corp.example", ContactID: "bob@corp.example", IsDirect: true,
		Chat: assistantwire.ToneChatMail, Account: "me@corp.example"}
	got := c.styleChain(context.Background(), target, c.toneCard(context.Background(), TonePlace(target), true), func() ([]string, *int, bool) { return lines(2), days(4), false },
		func() (string, bool) { return "", false })
	if got.Card != "CARD" {
		t.Fatalf("card = %q, want CARD", got.Card)
	}
	asked := tone.asked()
	if len(asked) != 2 {
		t.Fatalf("asked %d places, want 2", len(asked))
	}
	if asked[0].Signals.OwnerDays != nil {
		t.Fatalf("first ask has owner days %d, want unknown", *asked[0].Signals.OwnerDays)
	}
	if d := asked[1].Signals.OwnerDays; d == nil || *d != 4 {
		t.Fatalf("second ask has owner days %v, want 4", d)
	}
	if asked[1].Signals.Reach != assistantwire.ToneReachInternal || asked[1].Surface != assistantwire.ToneSurfaceInboxDraft {
		t.Fatalf("place = %+v, want internal mail at the inbox draft", asked[1])
	}
}

// A bot's chat and an empty target never ask for a card, even one bound to the conversation.
func TestGuidanceRefusesBotsAndEmptyTargetsBeforeTheCard(t *testing.T) {
	tone := &fakeTone{level: assistantwire.ToneLevelConversation, block: "CARD"}
	c := (&Component{}).SetTone(tone.resolve)
	for _, target := range []Target{
		{Source: "lark", Conversation: "oc_bot", IsDirect: true, IsBot: true},
		{},
	} {
		if g := c.GuidanceForTarget(context.Background(), target, nil, false); !g.Empty() {
			t.Fatalf("guidance for %+v = %+v, want none", target, g)
		}
	}
	if n := len(tone.asked()); n != 0 {
		t.Fatalf("asked %d places, want none", n)
	}
}

// The place a draft goes is built from its target alone: the channel the source folds to, contact or group, the
// conversation and contact as channel:id, the chat's shape, and internal reach only for mail between two addresses of
// one organisation's own domain.
func TestTonePlaceFromTarget(t *testing.T) {
	long := strings.Repeat("x", assistantwire.ToneRefMost)
	cases := []struct {
		name   string
		target Target
		want   assistantwire.TonePlace
	}{
		{name: "lark direct chat", target: Target{Source: "larkcli", Conversation: "oc_1", ContactID: "ou_1", IsDirect: true, Chat: ChatShape(true, false, false)},
			want: assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceContact, Channel: "lark",
				Conversation: "lark:oc_1", Contact: "lark:ou_1", Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatDirect}}},
		{name: "lark group", target: Target{Source: "lark", Conversation: "oc_2", Chat: ChatShape(false, true, false)},
			want: assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceGroup, Channel: "lark",
				Conversation: "lark:oc_2", Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatGroup}}},
		{name: "lark topic group", target: Target{Source: "larksync", Conversation: "oc_3", Chat: ChatShape(false, true, true)},
			want: assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceGroup, Channel: "lark",
				Conversation: "lark:oc_3", Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatTopic}}},
		{name: "internal mail", target: Target{Source: "mail", Conversation: "acc-bob@corp.example", ContactID: "bob@corp.example", IsDirect: true,
			Chat: assistantwire.ToneChatMail, Account: "Me@Corp.Example"},
			want: assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceContact, Channel: "mail",
				Conversation: "mail:acc-bob@corp.example", Contact: "mail:bob@corp.example",
				Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatMail, Reach: assistantwire.ToneReachInternal}}},
		{name: "external mail", target: Target{Source: "mail", Conversation: "acc-bob@other.example", ContactID: "bob@other.example", IsDirect: true,
			Chat: assistantwire.ToneChatMail, Account: "me@corp.example"},
			want: assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceContact, Channel: "mail",
				Conversation: "mail:acc-bob@other.example", Contact: "mail:bob@other.example", Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatMail}}},
		{name: "public provider mail", target: Target{Source: "mail", Conversation: "acc-bob@gmail.com", ContactID: "bob@gmail.com", IsDirect: true,
			Chat: assistantwire.ToneChatMail, Account: "me@gmail.com"},
			want: assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceContact, Channel: "mail",
				Conversation: "mail:acc-bob@gmail.com", Contact: "mail:bob@gmail.com", Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatMail}}},
		{name: "mail without the owner's address", target: Target{Source: "mail", Conversation: "acc-bob@corp.example", ContactID: "bob@corp.example",
			IsDirect: true, Chat: assistantwire.ToneChatMail},
			want: assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceContact, Channel: "mail",
				Conversation: "mail:acc-bob@corp.example", Contact: "mail:bob@corp.example", Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatMail}}},
		{name: "connector with an unknown shape", target: Target{Source: "github", Conversation: "org/repo#1", Chat: ChatShape(false, false, false)},
			want: assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceGroup, Channel: "github",
				Conversation: "github:org/repo#1"}},
		{name: "source that is no channel token", target: Target{Source: "My Source", Conversation: "c1", ContactID: "p1", IsDirect: true},
			want: assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceContact}},
		{name: "reference too long", target: Target{Source: "lark", Conversation: long, Chat: assistantwire.ToneChatGroup},
			want: assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceGroup, Channel: "lark",
				Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatGroup}}},
		{name: "knowledge base chat only", target: Target{KbChat: "lark-oc_9"},
			want: assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceGroup}},
		{name: "tone adaptation", target: Target{Source: "lark", Conversation: "oc_4", Surface: assistantwire.ToneSurfaceToneAdapt},
			want: assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceToneAdapt, Audience: assistantwire.ToneAudienceGroup, Channel: "lark",
				Conversation: "lark:oc_4"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := json.Marshal(TonePlace(tc.target))
			want, _ := json.Marshal(tc.want)
			if string(got) != string(want) {
				t.Fatalf("place = %s\nwant    %s", got, want)
			}
		})
	}
}

// The setting a draft's place derives is the formal one whenever a signal is missing: internal mail and a direct chat
// the owner writes in often are familiar, so they get the casual card of the default bindings; mail outside the
// organisation or between public-provider addresses, a group of unknown size and a chat of unknown shape get the
// formal one.
func TestTonePlaceSettingPicksTheDefaultRegister(t *testing.T) {
	cards := []assistantwire.ToneCard{
		{ID: "tc_00000000000000aa", Version: 1, Name: "my tone - casual", Rules: "Loose and short.", Source: assistantwire.ToneCardSourceHandWritten,
			DefaultUse: assistantwire.ToneDefaultUseOutwardCasual},
		{ID: "tc_00000000000000bb", Version: 1, Name: "my tone - formal", Rules: "Careful and complete.", Source: assistantwire.ToneCardSourceHandWritten,
			DefaultUse: assistantwire.ToneDefaultUseOutwardFormal},
	}
	bindings, err := tonecardadapt.Defaults(cards)
	if err != nil {
		t.Fatal(err)
	}
	set := assistantwire.ToneSet{Revision: 1, Cards: cards, Bindings: bindings}
	resolve := func(_ context.Context, p assistantwire.TonePlace) assistantwire.ToneResolution {
		r := tonecardadapt.Resolve(set, p)
		if r.Card != nil {
			r.Block = r.Card.Name
		}
		return r
	}
	mail := func(peer, own string) Target {
		return Target{Source: "mail", Conversation: "acc-" + peer, ContactID: peer, IsDirect: true, Chat: assistantwire.ToneChatMail, Account: own}
	}
	dm := Target{Source: "lark", Conversation: "oc_1", ContactID: "ou_1", IsDirect: true, Chat: ChatShape(true, false, false)}
	group := Target{Source: "lark", Conversation: "oc_2", Chat: ChatShape(false, true, false)}
	cases := []struct {
		name    string
		target  Target
		days    *int
		setting assistantwire.ToneSetting
		card    string
	}{
		{"internal mail written on 3 days", mail("bob@corp.example", "me@corp.example"), days(3), assistantwire.ToneSettingFamiliar, "my tone - casual"},
		{"internal mail written on 2 days", mail("bob@corp.example", "me@corp.example"), days(2), assistantwire.ToneSettingLargeGroup, "my tone - formal"},
		{"external mail", mail("bob@other.example", "me@corp.example"), days(30), assistantwire.ToneSettingPublicProfessional, "my tone - formal"},
		{"public provider mail", mail("bob@gmail.com", "me@gmail.com"), days(30), assistantwire.ToneSettingPublicProfessional, "my tone - formal"},
		// A chat's reach is known here only for mail: a Lark chat may be external, so it is as formal as an external one.
		{"direct chat written on 30 days", dm, days(30), assistantwire.ToneSettingPublicProfessional, "my tone - formal"},
		{"direct chat with days unknown", dm, nil, assistantwire.ToneSettingPublicProfessional, "my tone - formal"},
		{"group of unknown size", group, days(30), assistantwire.ToneSettingPublicProfessional, "my tone - formal"},
		{"chat of unknown shape", Target{Source: "github", Conversation: "org/repo#1"}, days(30), assistantwire.ToneSettingPublicProfessional, "my tone - formal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := TonePlace(tc.target)
			p.Signals.OwnerDays = tc.days
			if got := tonecardadapt.Setting(p.Signals); got != tc.setting {
				t.Fatalf("setting = %q, want %q", got, tc.setting)
			}
			c := (&Component{}).SetTone(resolve)
			g := c.styleChain(context.Background(), tc.target, c.toneCard(context.Background(), TonePlace(tc.target), true), func() ([]string, *int, bool) { return nil, tc.days, false },
				func() (string, bool) { return "", false })
			if g.Card != tc.card {
				t.Fatalf("card = %q, want %q", g.Card, tc.card)
			}
		})
	}
}

// The tone adaptation's prompt carries the card bound to its surface only when it writes as the owner, a reply that
// spells the card's tag is refused, and with no card the prompt is the one it was before cards.
func TestOutboundToneAdaptToneCard(t *testing.T) {
	f := newFakeHub()
	f.hello.Owner = "Example Owner"
	fullHeaders := map[string]string{RoleHeader: roleFull, assistantwire.DeviceIDHeader: "dev_web_1"}
	post := func(t *testing.T, s *Component, from, to, reply string) (int, ai.Request) {
		t.Helper()
		var captured ai.Request
		s.toneAdaptModel = &fakeToneModel{fn: func(_ context.Context, req ai.Request) (ai.Reply, error) {
			captured = req
			return ai.Reply{Text: reply}, nil
		}}
		body, _ := json.Marshal(assistantwire.OutboundToneAdaptRequest{Text: "Example Owner will review the plan tomorrow and reply then.",
			FromIdentity: from, ToIdentity: to, Locale: "en"})
		rec, _ := postToneAdapt(t, s, string(body), fullHeaders)
		return rec.Code, captured
	}
	block := `<tone-card name="formal">` + "\nWrite in full sentences.\n</tone-card>"

	plain := newTestService(t, f)
	code, before := post(t, plain, "bot", "user", "I will review the plan tomorrow and reply then.")
	if code != http.StatusOK || strings.Contains(before.System, "tone-card") {
		t.Fatalf("no resolver: status=%d system=%q", code, before.System)
	}

	none := newTestService(t, f)
	none.SetTone((&fakeTone{level: assistantwire.ToneLevelNone}).resolve)
	if code, got := post(t, none, "bot", "user", "I will review the plan tomorrow and reply then."); code != http.StatusOK ||
		stripNonces(got.System) != stripNonces(before.System) {
		t.Fatalf("no card: status=%d system changed:\n%s\nwant\n%s", code, got.System, before.System)
	}

	tone := &fakeTone{level: assistantwire.ToneLevelSurface, block: block}
	s := newTestService(t, f)
	s.SetTone(tone.resolve)
	code, got := post(t, s, "bot", "user", "I will review the plan tomorrow and reply then.")
	if code != http.StatusOK || !strings.HasSuffix(got.System, "\n\n"+block) {
		t.Fatalf("card: status=%d system=%q", code, got.System)
	}
	if asked := tone.asked(); len(asked) != 1 || asked[0].Surface != assistantwire.ToneSurfaceToneAdapt || asked[0].Audience != "" {
		t.Fatalf("asked %+v, want the tone adaptation surface alone", asked)
	}
	// A send of an adaptation's text as it came back names the card the adaptation wrote it with (#28985), none
	// included; any other text keeps its draft's.
	adaptedText, draftCard := "I will review the plan tomorrow and reply then.", proto.ToneCardRef{ID: "tc_00000000000000c9", Version: 1}
	if s.ToneCardFor(" "+adaptedText+"\n", draftCard) != fakeToneCard || none.ToneCardFor(adaptedText, draftCard) != (proto.ToneCardRef{}) ||
		s.ToneCardFor("I will review the plan tomorrow.", draftCard) != draftCard || newTestService(t, f).ToneCardFor(adaptedText, draftCard) != draftCard {
		t.Fatal("ToneCardFor: an adaptation's card")
	}
	if code, _ := post(t, s, "bot", "user", "<tone-card>I will review the plan tomorrow and reply then."); code != http.StatusUnprocessableEntity {
		t.Fatalf("leaked tag: status=%d, want 422", code)
	}
	if code, got := post(t, s, "user", "bot", "Example Owner will review the plan tomorrow and reply then."); code != http.StatusOK ||
		strings.Contains(got.System, "tone-card") {
		t.Fatalf("user_to_bot: status=%d system=%q", code, got.System)
	}
}

// stripNonces blanks the per-request nonce tags, so two renders of one prompt compare equal.
func stripNonces(s string) string {
	for _, prefix := range []string{"draft_", "style_samples_", "style_profile_"} {
		for i := strings.Index(s, prefix); i >= 0; i = strings.Index(s, prefix) {
			end := min(i+len(prefix)+16, len(s))
			s = s[:i] + "NONCE" + s[end:]
		}
	}
	return s
}

// The adaptations remembered are bounded in time and number: one older than adaptedKeep, or the oldest past
// adaptedMost, is forgotten and its text keeps its draft's card.
func TestAdaptedCardsAreBounded(t *testing.T) {
	c, now := &Component{}, time.Now()
	draft := proto.ToneCardRef{ID: "tc_00000000000000c9", Version: 1}
	c.adapted("old", fakeToneCard, now.Add(-adaptedKeep-time.Minute))
	if c.ToneCardFor("old", draft) != draft {
		t.Fatal("an adaptation past adaptedKeep still names its card")
	}
	for i := range adaptedMost + 1 {
		c.adapted(fmt.Sprint("text ", i), fakeToneCard, now.Add(time.Duration(i)*time.Millisecond))
	}
	if c.ToneCardFor("text 0", draft) != draft || c.ToneCardFor("text 1", draft) != fakeToneCard || len(c.adaptedCards.byID) != adaptedMost {
		t.Fatalf("bound: %d kept", len(c.adaptedCards.byID))
	}
	c.adapted("text 7", draft, now.Add(time.Second)) // an adaptation of a text it remembers replaces it, the oldest stays
	if c.ToneCardFor("text 1", draft) != fakeToneCard || c.ToneCardFor("text 7", fakeToneCard) != draft || len(c.adaptedCards.byID) != adaptedMost {
		t.Fatalf("again: %d kept", len(c.adaptedCards.byID))
	}
}
