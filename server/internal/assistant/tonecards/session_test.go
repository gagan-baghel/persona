package tonecards_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/tonecards"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// sessionSets is a store holding one set.
type sessionSets struct{ set assistantwire.ToneSet }

func (s *sessionSets) Current(context.Context) (assistantwire.ToneSet, error) { return s.set, nil }
func (s *sessionSets) At(context.Context, assistantwire.ToneRevision) (assistantwire.ToneSet, error) {
	return s.set, nil
}
func (s *sessionSets) Save(_ context.Context, _ assistantwire.ToneRevision, next assistantwire.ToneSet, _, _ string, _ assistantwire.ToneApprovalID) (assistantwire.ToneSet, error) {
	s.set = next
	return next, nil
}
func (s *sessionSets) SavedBy(context.Context, assistantwire.ToneApprovalID) (assistantwire.ToneRevision, error) {
	return 0, nil
}
func (s *sessionSets) CardVersion(context.Context, assistantwire.ToneCardID) (assistantwire.ToneCardVersion, error) {
	return 0, nil
}

// sessionHost is a Host over one set, in English.
type sessionHost struct{ sets *sessionSets }

func (h sessionHost) Store() tonecards.Sets                               { return h.sets }
func (h sessionHost) Now() time.Time                                      { return time.Now() }
func (h sessionHost) Owner(context.Context) string                        { return "Sam" }
func (h sessionHost) AssistantName(context.Context) string                { return "" }
func (h sessionHost) Lang(context.Context) assistantwire.ToneLang         { return assistantwire.ToneLangEN }
func (h sessionHost) Changed(context.Context, assistantwire.ToneRevision) {}
func (h sessionHost) AskOwner(context.Context, tonecards.Ask) (assistantwire.ToneApprovalID, error) {
	return "", nil
}
func (h sessionHost) Proposal(context.Context, assistantwire.ToneApprovalID) (assistantwire.ToneProposalStatus, error) {
	return assistantwire.ToneProposalStatus{}, nil
}

const (
	ownerRules   = "OWNER-SENTINEL keep it short"
	outwardRules = "OUTWARD-SENTINEL formal and complete"
	pushRules    = "PUSH-SENTINEL one line"
	larkRules    = "LARK-SENTINEL"
)

func sessionComponent(bindings ...assistantwire.ToneBinding) *tonecards.Component {
	card := func(id, name, rules string) assistantwire.ToneCard {
		return assistantwire.ToneCard{ID: assistantwire.ToneCardID(id), Version: 1, Name: name, Rules: rules,
			Source: assistantwire.ToneCardSourceHandWritten}
	}
	set := assistantwire.ToneSet{Revision: 1, Cards: []assistantwire.ToneCard{card("tc_00000000000000a1", "mine", ownerRules),
		card("tc_00000000000000a2", "formal", outwardRules), card("tc_00000000000000a3", "push", pushRules),
		card("tc_00000000000000a4", "lark", larkRules)}, Bindings: bindings}
	return tonecards.New(sessionHost{&sessionSets{set: set}})
}

// The defaults' shape: the owner's card for the owner, the formal card for the formal settings.
var sessionBindings = []assistantwire.ToneBinding{
	{Audience: assistantwire.ToneAudienceOwner, Card: "tc_00000000000000a1"},
	{Setting: assistantwire.ToneSettingPublicProfessional, Card: "tc_00000000000000a2"},
	{Setting: assistantwire.ToneSettingLargeGroup, Card: "tc_00000000000000a2"},
}

// Every conversation kind gets the owner's card, the outward card or none, and the outward places with no chat facts
// take the formal setting. None is "" for a conversation the manager knows never carries one (it clears a card kept
// from before), and left out where it cannot tell, for a public mention's turn and for a start (nothing to clear).
func TestSessionBlockClassifiesConversations(t *testing.T) {
	c := sessionComponent(sessionBindings...)
	ctx := context.Background()
	known := tonecards.NewSession("s1").Known(true)
	for _, tc := range []struct {
		name string
		s    tonecards.Session
		want string // "owner", "outward", "cleared" (carries an empty block) or "" (left out)
	}{
		{"unknown", tonecards.NewSession("s1"), ""},
		{"unknown main", tonecards.NewSession("s1").Main(true), ""},
		{"main", known.Main(true), "owner"},
		{"main starting", tonecards.NewSession("").Known(true).Main(true), "owner"},
		{"side chat", known.Origin("user", "", ""), "owner"},
		{"aside", known.Origin("aside", "conv1", ""), "owner"},
		{"weekly review", known.Origin("weekly_review", "r1", ""), "owner"},
		{"meeting follow-up", known.Origin("meeting_followup", "m1", ""), "owner"},
		{"channel conversation (may answer mentions as the owner)", known.Origin("channel", "feishu", ""), "cleared"},
		{"scheduled task", known.Origin("task", "t1", "").Scheduled(true), "owner"},
		{"task worker", known.Origin("task", "", ""), "cleared"},
		{"background supervisor", known.Origin("task", "", "").Background(true), "cleared"},
		{"background as main", known.Main(true).Background(true), "cleared"},
		{"round fork", known.Origin("task", "", "").Background(true).Scheduled(true), "cleared"},
		{"guest", known.Origin("channel", "feishu", "").Guest(true), "cleared"},
		{"guest public", known.Origin("channel", "feishu", "").Guest(true).Public(true), ""},
		{"spawned", known.Origin("spawned", "", ""), "cleared"},
		{"subagent", known.Origin("subagent", "", ""), "cleared"},
		{"meeting room", known.Origin("meeting", "", ""), "cleared"},
		{"no origin", known, "cleared"},
		{"task worker starting", tonecards.NewSession("").Known(true).Origin("task", "", ""), ""},
		{"background starting", tonecards.NewSession("").Known(true).Background(true), ""},
		{"public mention (its message carries the card)", known.Origin("channel", "feishu", "").Public(true), ""},
		{"public mention in main", known.Main(true).Public(true), ""},
		{"inbox twin (its first message's chain decides)", known.Origin("inbox", "item1", ""), "cleared"},
		{"lark agent", known.Origin("lark_agent", "", "example-lark"), "outward"},
		{"extension", known.Origin("extension", "", "notes"), "outward"},
		{"opened by an extension", known.Origin("user", "", "notes"), "outward"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			block, owner, carries := c.SessionBlock(ctx, tc.s)
			switch tc.want {
			case "":
				if carries || block != "" || owner != "" {
					t.Fatalf("never-injected conversation carries a card: %v %q", carries, block)
				}
			case "cleared":
				if !carries || block != "" || owner != "" {
					t.Fatalf("conversation should carry an empty block: %v %q", carries, block)
				}
			case "owner":
				if !carries || !strings.Contains(block, ownerRules) || owner != block || strings.Contains(block, outwardRules) {
					t.Fatalf("owner-facing conversation: carries %v, block %q, owner %q", carries, block, owner)
				}
			case "outward":
				if !carries || !strings.Contains(block, outwardRules) || owner != "" || strings.Contains(block, ownerRules) {
					t.Fatalf("outward conversation: carries %v, block %q, owner %q", carries, block, owner)
				}
				if !strings.Contains(block, "in first person") {
					t.Fatalf("outward block is not written as the owner: %q", block)
				}
			}
		})
	}
}

// The AI twin's system layer carries only the owner's override for its item's conversation or person: the samples and
// the knowledge profile in its first message come before any less specific card.
func TestSessionBlockTwinCarriesOnlyItsOverride(t *testing.T) {
	ctx := context.Background()
	item := assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceContact,
		Channel: "lark", Conversation: "lark:oc_example", Contact: "lark:ou_example"}
	twin := tonecards.NewSession("s1").Known(true).Origin("inbox", "item1", "").Item(item)
	override := assistantwire.ToneBinding{Contact: "lark:ou_example", Card: "tc_00000000000000a4"}
	if block, _, carries := sessionComponent(append(sessionBindings, override)...).SessionBlock(ctx, twin); !carries ||
		!strings.Contains(block, larkRules) || !strings.Contains(block, "in first person") {
		t.Fatalf("the person's override is not carried: %v %q", carries, block)
	}
	if block, _, carries := sessionComponent(sessionBindings...).SessionBlock(ctx, twin); !carries || block != "" {
		t.Fatalf("a setting card reached the twin's system layer: %v %q", carries, block)
	}
}

// Once a set was saved, a set with no card left (the last card retired) still carries: "" clears what nodes keep.
func TestSessionBlockClearsTheLastRetiredCard(t *testing.T) {
	c := tonecards.New(sessionHost{&sessionSets{set: assistantwire.ToneSet{Revision: 3}}})
	if block, owner, carries := c.SessionBlock(context.Background(), tonecards.NewSession("s1").Known(true).Main(true)); !carries ||
		block != "" || owner != "" {
		t.Fatalf("an empty saved set must clear the slot: %v %q %q", carries, block, owner)
	}
}

// With no card stored nothing carries a card, so every send stays as it was.
func TestSessionBlockWithoutCards(t *testing.T) {
	c := tonecards.New(sessionHost{&sessionSets{}})
	if _, _, carries := c.SessionBlock(context.Background(), tonecards.NewSession("s1").Known(true).Main(true)); carries {
		t.Fatal("no cards must leave the key out")
	}
}

// The push card: the same card says once that it covers notifications; a different one follows the conversation's
// (alone when the conversation has none) and says it covers only notification and card text; none leaves the
// conversation's block alone.
func TestSessionBlockPush(t *testing.T) {
	ctx := context.Background()
	main := tonecards.NewSession("s1").Known(true).Main(true)
	owner := assistantwire.ToneBinding{Audience: assistantwire.ToneAudienceOwner, Card: "tc_00000000000000a1"}

	plain, _, _ := sessionComponent(owner, assistantwire.ToneBinding{Surface: assistantwire.ToneSurfacePush, Card: ""}).SessionBlock(ctx, main)
	if !strings.Contains(plain, ownerRules) || strings.Contains(plain, "notification") {
		t.Fatalf("no push card: %q", plain)
	}
	same, _, _ := sessionComponent(owner).SessionBlock(ctx, main)
	if strings.Count(same, ownerRules) != 1 || !strings.Contains(same, "notification and card text") {
		t.Fatalf("one card for both: %q", same)
	}
	both, _, _ := sessionComponent(owner, assistantwire.ToneBinding{Surface: assistantwire.ToneSurfacePush,
		Card: "tc_00000000000000a3"}).SessionBlock(ctx, main)
	conv, push := strings.Index(both, ownerRules), strings.Index(both, pushRules)
	if conv < 0 || push < conv || strings.Count(both, "<tone-card") != 2 {
		t.Fatalf("a different push card follows the conversation's: %q", both)
	}
	none, _, carries := sessionComponent(assistantwire.ToneBinding{Surface: assistantwire.ToneSurfacePush,
		Card: "tc_00000000000000a3"}).SessionBlock(ctx, main)
	if !carries || !strings.Contains(none, pushRules) || !strings.Contains(none, "it does not apply to your replies") {
		t.Fatalf("a push card alone covers only notification and card text: %v %q", carries, none)
	}
}

// Outward places name their channel: Lark's family folds to lark, an extension by its id.
func TestSessionBlockChannels(t *testing.T) {
	ctx := context.Background()
	known := tonecards.NewSession("s1").Known(true)
	lark := assistantwire.ToneBinding{Channel: "lark", Card: "tc_00000000000000a4"}
	notes := assistantwire.ToneBinding{Channel: "notes", Card: "tc_00000000000000a4"}
	c := sessionComponent(lark, notes) // a setting binding would be more specific than a channel one
	for _, s := range []tonecards.Session{known.Origin("lark_agent", "larkx", ""), known.Origin("extension", "", "notes")} {
		if block, _, _ := c.SessionBlock(ctx, s); !strings.Contains(block, larkRules) {
			t.Fatalf("channel binding missed: %q", block)
		}
	}
	if block, _, _ := c.SessionBlock(ctx, known.Origin("extension", "", "Bad Id")); strings.Contains(block, larkRules) {
		t.Fatal("an id a binding cannot name matched a channel binding")
	}
}

// What a conversation's prompt carries is noted where the caller puts it there, and only there: its slot (any
// conversation), its live snapshot (only where the owner reads it), a first message (Spoke). A question asked with
// neither, a public mention's turn, the AI twin's slot without an override and a push card leave the note as it was.
func TestSpokenNotesWhatThePromptCarries(t *testing.T) {
	ctx := context.Background()
	owner := proto.ToneCardRef{ID: "tc_00000000000000a1", Version: 1}
	c := sessionComponent(sessionBindings...)
	known := tonecards.NewSession("s1").Known(true)
	note := func(s tonecards.Session) proto.ToneCardRef { c.SessionBlock(ctx, s); return c.Spoken("s1") }

	if got := note(known.Main(true)); got != (proto.ToneCardRef{}) {
		t.Fatalf("a question noted a card: %+v", got)
	}
	if got := note(known.Main(true).Snapshot(true)); got != owner {
		t.Fatalf("the main chat's snapshot: %+v", got)
	}
	if got := note(known.Main(true).Slot(true).Public(true)); got != owner {
		t.Fatalf("a public mention's turn changed the note: %+v", got)
	}
	if got := note(known.Origin("lark_agent", "", "example-lark").Snapshot(true)); got != owner {
		t.Fatalf("an as-owner conversation's snapshot (which carries no card) changed the note: %+v", got)
	}
	if got := note(known.Origin("lark_agent", "", "example-lark").Slot(true)); got != (proto.ToneCardRef{ID: "tc_00000000000000a2", Version: 1}) {
		t.Fatalf("an as-owner conversation's slot: %+v", got)
	}
	if got := note(known.Origin("task", "", "").Slot(true)); got != (proto.ToneCardRef{}) {
		t.Fatalf("a conversation that never carries a card kept one: %+v", got)
	}

	// A push card covers only notification and card text, never a message the conversation sends.
	pushOnly := sessionComponent(assistantwire.ToneBinding{Surface: assistantwire.ToneSurfacePush, Card: "tc_00000000000000a3"})
	if block, _, _ := pushOnly.SessionBlock(ctx, known.Main(true).Slot(true)); !strings.Contains(block, pushRules) ||
		pushOnly.Spoken("s1") != (proto.ToneCardRef{}) {
		t.Fatalf("the push card was noted as the conversation's: %q %+v", block, pushOnly.Spoken("s1"))
	}

	// The AI twin writes with its first message's card until an override rides its slot, and with it again once the
	// override is removed; a restart that forgot the note falls back to the first card the item keeps (SpokenOr).
	item := assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceContact,
		Channel: "lark", Conversation: "lark:oc_example", Contact: "lark:ou_example"}
	first := proto.ToneCardRef{ID: "tc_00000000000000a2", Version: 7}
	twin := known.Origin("inbox", "item1", "").Item(item).First(first).Slot(true)
	if got := note(twin); got != first || c.SpokenOr("s1", proto.ToneCardRef{}) != first {
		t.Fatalf("the twin's slot without an override: %+v", got)
	}
	base := sessionBindings
	set := commit(t, c, "", assistantwire.ToneProposal{Base: 1, Bindings: &assistantwire.ToneBindingsChange{
		Bindings: append(slices.Clone(base), assistantwire.ToneBinding{Contact: "lark:ou_example", Card: "tc_00000000000000a4"})}})
	if got := note(twin); got != (proto.ToneCardRef{ID: "tc_00000000000000a4", Version: 1}) || c.SpokenOr("s1", first) != got {
		t.Fatalf("the twin's override: %+v", got)
	}
	commit(t, c, "", assistantwire.ToneProposal{Base: set.Revision, Bindings: &assistantwire.ToneBindingsChange{Bindings: base}})
	if block, _, carries := c.SessionBlock(ctx, twin); !carries || block != "" || c.Spoken("s1") != first {
		t.Fatalf("a removed override still noted: %q %+v", block, c.Spoken("s1"))
	}
	if got := note(known.Origin("inbox", "item1", "").Item(item).Slot(true)); got != (proto.ToneCardRef{}) || c.SpokenOr("s1", first) != first {
		t.Fatalf("a twin whose first message carried none: %+v", got)
	}
	c.Spoke("s1", proto.ToneCardRef{})
	if got := c.Spoken("s1"); got != (proto.ToneCardRef{}) {
		t.Fatalf("no card noted kept one: %+v", got)
	}
	var none *tonecards.Component // a component never made notes and answers nothing
	none.Spoke("s1", first)
	if none.Spoken("s1") != (proto.ToneCardRef{}) || none.SpokenOr("s1", first) != first {
		t.Fatal("a nil component")
	}
}

// A start has no id while its first message's prompt is built: its card is held and noted under the id the start
// returns. Under an id the manager chose it is noted at once, and taken back when the start makes another or fails; a
// note after the start finished belongs to no start.
func TestSpokenHoldsAStartsCard(t *testing.T) {
	c := sessionComponent(sessionBindings...)
	start := tonecards.NewSession("").Known(true).Origin("lark_agent", "", "").Slot(true)
	outward := proto.ToneCardRef{ID: "tc_00000000000000a2", Version: 1}
	ctx, st := c.Starting(context.Background(), "")
	c.SessionBlock(ctx, start)
	if c.Started(st, "s1"); c.Spoken("s1") != outward {
		t.Fatalf("a start's card: %+v", c.Spoken("s1"))
	}
	ctx, st = c.Starting(context.Background(), "s0")
	c.SessionBlock(ctx, start)
	c.Started(st, "s0")
	c.SessionBlock(ctx, tonecards.NewSession("").Known(true).Origin("user", "", "").Slot(true))
	if c.Started(st, "s0"); c.Spoken("s0") != outward {
		t.Fatalf("a note after the start changed it: %+v", c.Spoken("s0"))
	}
	ctx, st = c.Starting(context.Background(), "s_chosen")
	if c.SessionBlock(ctx, start); c.Spoken("s_chosen") != outward {
		t.Fatalf("a chosen id is not noted before the start returns: %+v", c.Spoken("s_chosen"))
	}
	if c.Started(st, "s_other"); c.Spoken("s_chosen") != (proto.ToneCardRef{}) || c.Spoken("s_other") != outward {
		t.Fatalf("a start that made another id: %+v %+v", c.Spoken("s_chosen"), c.Spoken("s_other"))
	}
	ctx, st = c.Starting(context.Background(), "s_failed")
	c.SessionBlock(ctx, start)
	if c.Started(st, ""); c.Spoken("s_failed") != (proto.ToneCardRef{}) {
		t.Fatalf("a failed start kept its card: %+v", c.Spoken("s_failed"))
	}
	c.SessionBlock(context.Background(), start) // no start held: nothing noted
	c.Started(nil, "s2")
	if c.Spoken("") != (proto.ToneCardRef{}) || c.Spoken("s2") != (proto.ToneCardRef{}) {
		t.Fatal("a start nobody held was noted")
	}
}

// The notes are bounded: past the bound the conversation noted longest ago goes, the others stay.
func TestSpokenIsBounded(t *testing.T) {
	c := sessionComponent()
	card := proto.ToneCardRef{ID: "tc_00000000000000a1", Version: 1}
	for i := range 4097 {
		c.Spoke(fmt.Sprint("s", i), card)
	}
	if c.Spoken("s0") != (proto.ToneCardRef{}) || c.Spoken("s1") != card || c.Spoken("s4096") != card {
		t.Fatalf("bound: %+v %+v %+v", c.Spoken("s0"), c.Spoken("s1"), c.Spoken("s4096"))
	}
}
