package tonecards_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/tonecards"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

func intp(n int) *int { return &n }

func ownerDraft() assistantwire.ToneCardDraft {
	return assistantwire.ToneCardDraft{Name: "Briefly", Rules: "Key points only; a full write-up only when a report is asked for.",
		Examples: []assistantwire.ToneExample{{Lang: assistantwire.ToneLangEN, Text: "Done. Two things left."}},
		Source:   assistantwire.ToneCardSourceHandWritten, DefaultUse: assistantwire.ToneDefaultUseOwner}
}

func casualDraft() assistantwire.ToneCardDraft {
	return assistantwire.ToneCardDraft{Name: "my tone – casual", Rules: "Relaxed and short, correct capitalization.",
		Source: assistantwire.ToneCardSourceFromHistory, DefaultUse: assistantwire.ToneDefaultUseOutwardCasual}
}

func formalDraft() assistantwire.ToneCardDraft {
	return assistantwire.ToneCardDraft{Name: "my tone – formal", Rules: "Conclusion first, then bullet points.",
		Source: assistantwire.ToneCardSourceFromHistory, DefaultUse: assistantwire.ToneDefaultUseOutwardFormal}
}

// commit plans p and commits it at once, as the owner allowing the card would.
func commit(t *testing.T, c *tonecards.Component, by string, p assistantwire.ToneProposal) assistantwire.ToneSet {
	t.Helper()
	ask, err := c.Plan(t.Context(), by, p)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	set, err := c.Commit(t.Context(), ask, "")
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	return set
}

func code(err error) string {
	var e *rpc.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func cardNamed(t *testing.T, set assistantwire.ToneSet, name string) assistantwire.ToneCard {
	t.Helper()
	for _, c := range set.Cards {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no card %q in %+v", name, set.Cards)
	return assistantwire.ToneCard{}
}

var (
	ownerPlace    = assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceMainChat, Audience: assistantwire.ToneAudienceOwner}
	familiarPlace = assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceContact,
		Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatDirect, Members: intp(2), OwnerDays: intp(6), Reach: assistantwire.ToneReachInternal}}
	bigGroupPlace = assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceChannelReply, Audience: assistantwire.ToneAudienceGroup,
		Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatGroup, Members: intp(40), OwnerDays: intp(20), Reach: assistantwire.ToneReachInternal}}
	agentPlace = assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceMainChat, Audience: assistantwire.ToneAudienceAgent}
)

// With no card stored every place resolves to none with an empty block, and nothing else changes.
func TestNoCardsResolvesNone(t *testing.T) {
	h := newHost(&memSets{})
	h.name = "Juniper"
	c := tonecards.New(h)
	for _, place := range []assistantwire.TonePlace{ownerPlace, familiarPlace, bigGroupPlace, agentPlace} {
		res := c.Resolve(t.Context(), place)
		if res.Level != assistantwire.ToneLevelNone || res.Card != nil || res.Block != "" {
			t.Fatalf("Resolve(%+v) = %+v, want none", place, res)
		}
		if res.AssistantName != "Juniper" {
			t.Fatalf("AssistantName = %q, want the Host's", res.AssistantName)
		}
	}
	if c.HasCards(t.Context()) || c.Revision(t.Context()) != 0 {
		t.Fatal("an empty store has cards or a revision")
	}
	// Without a database nothing resolves and nothing saves.
	bare := tonecards.New(newHost(nil))
	if res := bare.Resolve(t.Context(), ownerPlace); res.Level != assistantwire.ToneLevelNone {
		t.Fatalf("Resolve without a store = %+v", res)
	}
	if _, err := bare.Plan(t.Context(), "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{ownerDraft()}}); err == nil {
		t.Fatal("Plan without a store succeeded")
	}
}

// The first save that starts with no bindings and brings none binds each card by its default use: the owner's card
// where the owner reads, the casual register in the familiar setting, the formal one in large groups and public or
// professional settings, and no card for Agents.
func TestFirstSaveMakesTheDefaultBindings(t *testing.T) {
	h := newHost(&memSets{})
	c := tonecards.New(h)
	set := commit(t, c, "persona.example", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{ownerDraft(), casualDraft(), formalDraft()}})
	if set.Revision != 1 || len(set.Bindings) == 0 {
		t.Fatalf("first save = %+v, want revision 1 with default bindings", set)
	}
	id := regexp.MustCompile(`^tc_[0-9a-f]{16}$`)
	for _, card := range set.Cards {
		if !id.MatchString(string(card.ID)) || card.Version != 1 {
			t.Fatalf("new card %+v: want a tc_ id and version 1", card)
		}
	}
	for _, tc := range []struct {
		place   assistantwire.TonePlace
		card    string
		setting assistantwire.ToneSetting
	}{
		{ownerPlace, "Briefly", ""},
		{familiarPlace, "my tone – casual", assistantwire.ToneSettingFamiliar},
		{bigGroupPlace, "my tone – formal", assistantwire.ToneSettingLargeGroup},
		{assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceChannelReply, Audience: assistantwire.ToneAudienceGroup,
			Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatAnnouncement}}, "my tone – formal", assistantwire.ToneSettingPublicProfessional},
		// A missing signal never makes a setting casual: an unknown reach is as formal as an external one.
		{assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceContact,
			Signals: assistantwire.ToneSignals{Chat: assistantwire.ToneChatDirect, OwnerDays: intp(30)}}, "my tone – formal", assistantwire.ToneSettingPublicProfessional},
	} {
		res := c.Resolve(t.Context(), tc.place)
		if res.Card == nil || res.Card.Name != tc.card || res.Setting != tc.setting {
			t.Fatalf("Resolve(%+v) = %+v, want card %q in setting %q", tc.place, res, tc.card, tc.setting)
		}
		if !strings.Contains(res.Block, `<tone-card name="`) || !strings.Contains(res.Block, res.Card.Rules) {
			t.Fatalf("block = %q, want the card inside the guardrail", res.Block)
		}
	}
	if res := c.Resolve(t.Context(), agentPlace); res.Card != nil || res.Block != "" {
		t.Fatalf("an Agent got a card: %+v", res)
	}
	if len(h.changed) != 1 || h.changed[0] != 1 {
		t.Fatalf("Host.Changed = %v, want [1]", h.changed)
	}
	// The owner clears every binding of the cards they keep: a later edit does not bring the defaults back.
	cleared := commit(t, c, "persona.example", assistantwire.ToneProposal{Base: set.Revision, Bindings: &assistantwire.ToneBindingsChange{}})
	edited := ownerDraft()
	edited.ID, edited.Rules = set.Cards[slices.IndexFunc(set.Cards, func(c assistantwire.ToneCard) bool { return c.Name == "Briefly" })].ID, "Even shorter."
	if again := commit(t, c, "persona.example", assistantwire.ToneProposal{Base: cleared.Revision,
		Cards: []assistantwire.ToneCardDraft{edited}}); len(again.Bindings) != 0 {
		t.Fatalf("defaults came back after the owner cleared them: %+v", again.Bindings)
	}
}

// The owner's card in the main chat names the assistant and the owner, speaks in the place's language with that
// language's examples only, and says it covers notifications when the push surface resolves to the same card.
func TestResolveRendersTheBlockInTheLanguage(t *testing.T) {
	h := newHost(&memSets{})
	h.name = "Juniper"
	c := tonecards.New(h)
	draft := ownerDraft()
	draft.Examples = append(draft.Examples, assistantwire.ToneExample{Lang: assistantwire.ToneLangJA, Text: "完了。残りは二つ。"})
	commit(t, c, "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{draft}})
	en := c.Resolve(t.Context(), ownerPlace)
	if !strings.Contains(en.Block, "Juniper") || !strings.Contains(en.Block, "Alex") || !strings.Contains(en.Block, "Done. Two things left.") ||
		strings.Contains(en.Block, "完了") || !strings.Contains(en.Block, "notification") {
		t.Fatalf("en block = %q", en.Block)
	}
	place := ownerPlace
	place.Lang = assistantwire.ToneLangJA
	ja := c.Resolve(t.Context(), place)
	if !strings.Contains(ja.Block, "完了。残りは二つ。") || strings.Contains(ja.Block, "Done.") {
		t.Fatalf("ja block = %q", ja.Block)
	}
}

// A changed card takes its next version, an unchanged one keeps its version, and a proposal that changes nothing is
// refused.
func TestVersionsFollowContent(t *testing.T) {
	c := tonecards.New(newHost(&memSets{}))
	set := commit(t, c, "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{ownerDraft(), casualDraft()}})
	owner, casual := cardNamed(t, set, "Briefly"), cardNamed(t, set, "my tone – casual")
	changed := ownerDraft()
	changed.ID, changed.Rules = owner.ID, "Even shorter."
	same := casualDraft()
	same.ID = casual.ID
	set = commit(t, c, "", assistantwire.ToneProposal{Base: 1, Cards: []assistantwire.ToneCardDraft{changed, same}})
	if v := cardNamed(t, set, "Briefly").Version; v != 2 {
		t.Fatalf("changed card version = %d, want 2", v)
	}
	if v := cardNamed(t, set, "my tone – casual").Version; v != 1 {
		t.Fatalf("unchanged card version = %d, want 1", v)
	}
	if _, err := c.Plan(t.Context(), "", assistantwire.ToneProposal{Base: 2, Cards: []assistantwire.ToneCardDraft{same}}); code(err) != assistantwire.CodeToneInvalid {
		t.Fatalf("a proposal that changes nothing: %v, want tone_invalid", err)
	}
	unknown := ownerDraft()
	unknown.ID = "tc_00000000000000ff"
	if _, err := c.Plan(t.Context(), "", assistantwire.ToneProposal{Base: 2, Cards: []assistantwire.ToneCardDraft{unknown}}); code(err) != assistantwire.CodeToneInvalid {
		t.Fatalf("changing an unknown card: %v, want tone_invalid", err)
	}
}

// Retiring a card removes it and, when the proposal keeps the bindings, the bindings that named it.
func TestRetireDropsItsBindings(t *testing.T) {
	c := tonecards.New(newHost(&memSets{}))
	set := commit(t, c, "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{ownerDraft(), casualDraft()}})
	casual := cardNamed(t, set, "my tone – casual")
	set = commit(t, c, "", assistantwire.ToneProposal{Base: 1, Retire: []assistantwire.ToneCardID{casual.ID}})
	for _, b := range set.Bindings {
		if b.Card == casual.ID {
			t.Fatalf("binding %+v still names the retired card", b)
		}
	}
	if res := c.Resolve(t.Context(), familiarPlace); res.Card != nil {
		t.Fatalf("the retired card still speaks: %+v", res)
	}
	if res := c.Resolve(t.Context(), ownerPlace); res.Card == nil || res.Card.Name != "Briefly" {
		t.Fatalf("the owner's card is gone: %+v", res)
	}
}

// A rollback makes a new revision equal to the earlier one; versions never go back: a card whose content differs from
// now takes the version after its last one, retired cards included, and one whose content is unchanged keeps its own.
func TestRollbackMakesANewRevision(t *testing.T) {
	c := tonecards.New(newHost(&memSets{}))
	set := commit(t, c, "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{ownerDraft(), casualDraft()}})
	owner, casual := cardNamed(t, set, "Briefly"), cardNamed(t, set, "my tone – casual")
	changed := casualDraft()
	changed.ID, changed.Rules = casual.ID, "Very relaxed."
	commit(t, c, "", assistantwire.ToneProposal{Base: 1, Cards: []assistantwire.ToneCardDraft{changed}}) // casual v2
	commit(t, c, "", assistantwire.ToneProposal{Base: 2, Retire: []assistantwire.ToneCardID{casual.ID}}) // casual gone
	if _, err := c.Plan(t.Context(), "", assistantwire.ToneProposal{Base: 3, RollbackTo: 1, Reason: "back", Cards: []assistantwire.ToneCardDraft{ownerDraft()}}); code(err) != assistantwire.CodeToneInvalid {
		t.Fatalf("a rollback with other changes: %v, want tone_invalid", err)
	}
	set = commit(t, c, "", assistantwire.ToneProposal{Base: 3, RollbackTo: 1})
	if set.Revision != 4 {
		t.Fatalf("rollback revision = %d, want 4", set.Revision)
	}
	back := cardNamed(t, set, "my tone – casual")
	if back.ID != casual.ID || back.Rules != casual.Rules || back.Version != 3 {
		t.Fatalf("restored card = %+v, want %s with the first rules at version 3", back, casual.ID)
	}
	if o := cardNamed(t, set, "Briefly"); o.Version != owner.Version {
		t.Fatalf("unchanged card version = %d, want %d", o.Version, owner.Version)
	}
	if res := c.Resolve(t.Context(), familiarPlace); res.Card == nil || res.Card.Version != 3 {
		t.Fatalf("after the rollback the familiar setting resolves to %+v", res)
	}
	if _, err := c.Plan(t.Context(), "", assistantwire.ToneProposal{Base: 4, RollbackTo: 4}); code(err) != assistantwire.CodeToneInvalid {
		t.Fatalf("a rollback to the current revision: %v, want tone_invalid", err)
	}
}

// A proposal on a stale base, and a planned change someone else saved before, are tone_conflict; so are two
// bindings at one level that could match one place.
func TestStaleBaseAndConflictsAreRefused(t *testing.T) {
	c := tonecards.New(newHost(&memSets{}))
	first, err := c.Plan(t.Context(), "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{ownerDraft()}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Plan(t.Context(), "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{casualDraft()}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Commit(t.Context(), first, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Commit(t.Context(), second, ""); code(err) != assistantwire.CodeToneConflict {
		t.Fatalf("committing on a stale base: %v, want tone_conflict", err)
	}
	if _, err := c.Plan(t.Context(), "", assistantwire.ToneProposal{Base: 0, Cards: []assistantwire.ToneCardDraft{casualDraft()}}); code(err) != assistantwire.CodeToneConflict {
		t.Fatalf("planning on a stale base: %v, want tone_conflict", err)
	}
	set, _ := c.Current(t.Context(), 0)
	card := set.Cards[0].ID
	overlapping := &assistantwire.ToneBindingsChange{Bindings: []assistantwire.ToneBinding{
		{Surface: assistantwire.ToneSurfaceInboxDraft, Card: card},
		{Surface: assistantwire.ToneSurfaceInboxDraft, Audience: assistantwire.ToneAudienceContact},
	}}
	if _, err := c.Plan(t.Context(), "", assistantwire.ToneProposal{Base: 1, Bindings: overlapping}); code(err) != assistantwire.CodeToneConflict {
		t.Fatalf("two surface-level bindings that meet: %v, want tone_conflict", err)
	}
	dangling := &assistantwire.ToneBindingsChange{Bindings: []assistantwire.ToneBinding{{Audience: assistantwire.ToneAudienceOwner, Card: "tc_00000000000000ff"}}}
	if _, err := c.Plan(t.Context(), "", assistantwire.ToneProposal{Base: 1, Bindings: dangling}); code(err) != assistantwire.CodeToneInvalid {
		t.Fatalf("a binding to no card: %v, want tone_invalid", err)
	}
}

// H4: a commit refreshes the cached set at once, so the next resolution speaks with the new card; a save another
// process made arrives once the cache is a minute old, answered from the cache at once and brought in by one read in
// the background (synctest waits for it).
func TestCommitRefreshesTheCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &memSets{}
		h := newHost(store)
		c := tonecards.New(h)
		set := commit(t, c, "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{ownerDraft()}})
		if res := c.Resolve(t.Context(), ownerPlace); res.Card == nil || res.Card.Version != 1 {
			t.Fatalf("after the first commit: %+v", res)
		}
		changed := ownerDraft()
		changed.ID, changed.Rules = set.Cards[0].ID, "One line answers."
		commit(t, c, "", assistantwire.ToneProposal{Base: 1, Cards: []assistantwire.ToneCardDraft{changed}})
		if res := c.Resolve(t.Context(), ownerPlace); res.Card == nil || res.Card.Version != 2 || !strings.Contains(res.Block, "One line answers.") {
			t.Fatalf("right after the second commit: %+v", res)
		}
		// Another process saves revision 3 straight into the store.
		other := tonecards.New(newHost(store))
		changed.Rules = "Bullet points."
		commit(t, other, "", assistantwire.ToneProposal{Base: 2, Cards: []assistantwire.ToneCardDraft{changed}})
		if res := c.Resolve(t.Context(), ownerPlace); res.Card.Version != 2 {
			t.Fatalf("a fresh cache read the store again: %+v", res)
		}
		h.advance(2 * time.Minute)
		if res := c.Resolve(t.Context(), ownerPlace); res.Card.Version != 2 {
			t.Fatalf("a stale cache did not answer from itself at once: %+v", res)
		}
		synctest.Wait() // the background read has landed
		if res := c.Resolve(t.Context(), ownerPlace); res.Card.Version != 3 {
			t.Fatalf("the background read never brought revision 3 in: %+v", res)
		}
	})
}

// heldSets reads the store at once but hands the next read's set back only when release closes, as a slow database
// would that read before a save landed; later reads are not held.
type heldSets struct {
	*memSets
	release chan struct{}
}

func (h *heldSets) Current(ctx context.Context) (assistantwire.ToneSet, error) {
	set, err := h.memSets.Current(ctx)
	h.mu.Lock()
	release := h.release
	h.release = nil
	h.mu.Unlock()
	if release != nil {
		<-release
	}
	return set, err
}

// Right after the owner allows a change (Commit), the next resolution speaks with it, also when a read of the store
// that began before the commit, on a stale cache, lands after it with the older set: an older revision never replaces
// a newer one in the cache.
func TestTheNextResolutionAfterACommitIsTheNewSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		held := &heldSets{memSets: &memSets{}}
		h := newHost(held)
		c := tonecards.New(h)
		set := commit(t, c, "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{ownerDraft()}})
		release := make(chan struct{})
		held.release = release
		h.advance(2 * time.Minute) // the cache is stale: the next resolution starts a read, which reads revision 1 and waits
		if res := c.Resolve(t.Context(), ownerPlace); res.Revision != 1 {
			t.Fatalf("the stale cache answered %+v", res)
		}
		synctest.Wait() // the read has taken revision 1 and waits
		changed := ownerDraft()
		changed.ID, changed.Rules = set.Cards[0].ID, "Allowed on the phone."
		commit(t, c, "", assistantwire.ToneProposal{Base: 1, Cards: []assistantwire.ToneCardDraft{changed}})
		if res := c.Resolve(t.Context(), ownerPlace); res.Revision != 2 || !strings.Contains(res.Block, "Allowed on the phone.") {
			t.Fatalf("the resolution right after the commit: %+v", res)
		}
		close(release)
		synctest.Wait() // the older read has landed
		if res := c.Resolve(t.Context(), ownerPlace); res.Revision != 2 || !strings.Contains(res.Block, "Allowed on the phone.") {
			t.Fatalf("an older read replaced the committed set: %+v", res)
		}
	})
}

// blockingSets is a store whose reads wait until released, as a database in trouble would.
type blockingSets struct {
	*memSets
	release chan struct{}
	reads   chan struct{}
}

func (b *blockingSets) Current(ctx context.Context) (assistantwire.ToneSet, error) {
	b.reads <- struct{}{}
	select {
	case <-b.release:
	case <-ctx.Done():
		return assistantwire.ToneSet{}, ctx.Err()
	}
	return b.memSets.Current(ctx)
}

// A stale cache is served at once while the store is slow: resolutions never queue behind the read, which only one
// caller starts.
func TestASlowStoreNeverHoldsUpAResolution(t *testing.T) {
	mem := &memSets{}
	h := newHost(mem)
	commit(t, tonecards.New(h), "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{ownerDraft()}})
	slow := &blockingSets{memSets: mem, release: make(chan struct{}), reads: make(chan struct{}, 8)}
	sh := newHost(slow)
	c := tonecards.New(sh)
	close(slow.release) // the first read after a start is waited for
	if res := c.Resolve(t.Context(), ownerPlace); res.Card == nil {
		t.Fatalf("the first read: %+v", res)
	}
	<-slow.reads
	slow.release = make(chan struct{})
	sh.advance(2 * time.Minute)
	began := time.Now()
	for range 20 {
		if res := c.Resolve(t.Context(), ownerPlace); res.Card == nil {
			t.Fatalf("a stale cache answered no card: %+v", res)
		}
	}
	if took := time.Since(began); took > time.Second {
		t.Fatalf("20 resolutions on a stale cache took %v while the store was slow", took)
	}
	<-slow.reads // the one read the stale cache started
	select {
	case <-slow.reads:
		t.Fatal("a second read started while one was under way")
	default:
	}
	close(slow.release)
}

// The owner's card names the extension, the reason, the cards added, changed and removed with their versions and
// everything each says, and every binding changed in plain words, in each language; Outward tells a change that
// reaches what is written as the owner.
func TestSummaryAndOutward(t *testing.T) {
	h := newHost(&memSets{})
	c := tonecards.New(h)
	ask, err := c.Plan(t.Context(), "persona.example", assistantwire.ToneProposal{Reason: "Learned from your chats.",
		Cards: []assistantwire.ToneCardDraft{ownerDraft(), casualDraft(), formalDraft()}})
	if err != nil {
		t.Fatal(err)
	}
	en := ask.Summary(i18n.En)
	for _, want := range []string{"persona.example asks to change your tone cards: 3 new cards; 5 binding changes (3 for messages sent as you).",
		"persona.example says: Learned from your chats.",
		"New card “my tone – casual” (version 1)", "  Rules:\n    Relaxed and short, correct capitalization.",
		"  Examples (1):\n    1. English: Done. Two things left.", "  No examples", "  Voice: the default voice",
		"Use “my tone – formal” for large groups", "Use “Briefly” for what you read", "Use no card for messages to Agents"} {
		if !strings.Contains(en, want) {
			t.Fatalf("en summary lacks %q:\n%s", want, en)
		}
	}
	for _, l := range []i18n.Lang{i18n.ZhHans, i18n.Ja} {
		s := ask.Summary(l)
		if !strings.Contains(s, "persona.example") || !strings.Contains(s, "my tone – casual") || strings.Contains(s, "assistant-tone.") {
			t.Fatalf("%s summary:\n%s", l, s)
		}
	}
	if !ask.Outward() {
		t.Fatal("binding outward registers is not Outward")
	}
	if _, err := c.Commit(t.Context(), ask, ""); err != nil {
		t.Fatal(err)
	}
	set, _ := c.Current(t.Context(), 0)
	owner := cardNamed(t, set, "Briefly")
	changed := ownerDraft()
	changed.ID, changed.Rules = owner.ID, "Shorter."
	ask, err = c.Plan(t.Context(), "", assistantwire.ToneProposal{Base: 1, Cards: []assistantwire.ToneCardDraft{changed}})
	if err != nil {
		t.Fatal(err)
	}
	if ask.Outward() {
		t.Fatal("a change to the owner's own card is Outward")
	}
	if s := ask.Summary(i18n.En); !strings.HasPrefix(s, "Change your tone cards: 1 changed card.\n") || !strings.Contains(s, "Changed card “Briefly” (version 1 → 2)") {
		t.Fatalf("owner summary:\n%s", s)
	}
}

// What the owner's Allow commits is all on the card: rules that differ only after their 240th character, every
// example in every language, the voice, and every binding however many change; a change the card could not show in
// full is refused, never cut.
func TestTheCardShowsEverythingItCommits(t *testing.T) {
	c := tonecards.New(newHost(&memSets{}))
	long := strings.Repeat("Keep it short. ", 20) // 300 runes
	draft := func(tail string) assistantwire.ToneCardDraft {
		d := ownerDraft()
		d.Rules = long + tail + "\nSecond line."
		d.Voice = "voice-calm"
		d.Examples = []assistantwire.ToneExample{{Lang: assistantwire.ToneLangEN, Text: "Done.\nTwo things left."},
			{Lang: assistantwire.ToneLangZHHans, Text: "好了，还剩两件。"}, {Lang: assistantwire.ToneLangJA, Text: "完了。残り二つ。"}}
		return d
	}
	a, err := c.Plan(t.Context(), "persona.example", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{draft("Never say sorry.")}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Plan(t.Context(), "persona.example", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{draft("Always say sorry.")}})
	if err != nil {
		t.Fatal(err)
	}
	en := a.Summary(i18n.En)
	if en == b.Summary(i18n.En) || !strings.Contains(en, "Never say sorry.") {
		t.Fatalf("rules that differ after their 240th character read the same on the card:\n%s", en)
	}
	for _, want := range []string{"    Second line.", "  Examples (3):", "    1. English: Done.\n                Two things left.",
		"    2. Chinese: 好了，还剩两件。", "    3. Japanese: 完了。残り二つ。", "  Voice: voice-calm"} {
		if !strings.Contains(en, want) {
			t.Fatalf("the card lacks %q:\n%s", want, en)
		}
	}
	// Twenty bindings, one for each conversation: every one is a line of its own, none folded away.
	var bindings []assistantwire.ToneBinding
	for i := range 20 {
		bindings = append(bindings, assistantwire.ToneBinding{Conversation: assistantwire.ToneConversation("app:session-" + itoa(i)), Card: "tc_00000000000000a1"})
	}
	withID := ownerDraft()
	withID.ID = "tc_00000000000000a1"
	many, err := c.Plan(t.Context(), "persona.example", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{withID},
		Bindings: &assistantwire.ToneBindingsChange{Bindings: bindings}})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(many.Summary(i18n.En), "Use “Briefly” for in conversation app:session-"); got != 20 {
		t.Fatalf("%d of 20 binding lines on the card:\n%s", got, many.Summary(i18n.En))
	}
	// Sixteen cards at their limits cannot all be shown: refused as too large, with nothing planned.
	var full []assistantwire.ToneCardDraft
	for i := range assistantwire.ToneCardsMost {
		d := ownerDraft()
		d.Name, d.Rules, d.DefaultUse, d.Examples = "Card "+itoa(i), strings.Repeat("r", assistantwire.ToneCardRulesMost), "", nil
		for range assistantwire.ToneCardExamplesMost {
			d.Examples = append(d.Examples, assistantwire.ToneExample{Lang: assistantwire.ToneLangEN, Text: strings.Repeat("e", assistantwire.ToneCardExampleMost)})
		}
		full = append(full, d)
	}
	if _, err := c.Plan(t.Context(), "persona.example", assistantwire.ToneProposal{Cards: full}); code(err) != assistantwire.CodeToneTooLarge {
		t.Fatalf("a change too large to show: %v, want tone_too_large", err)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// The card's first line is the server's outline of the change, never the proposer's words: a list row that shows a
// few lines shows what changes. The proposer's reason comes after it, as its own statement, in every language.
func TestTheCardOpensWithTheServersOutline(t *testing.T) {
	c := tonecards.New(newHost(&memSets{}))
	commit(t, c, "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{ownerDraft(), casualDraft()}})
	set, _ := c.Current(t.Context(), 0)
	changed := ownerDraft()
	changed.ID, changed.Rules = cardNamed(t, set, "Briefly").ID, "Shorter."
	reason := "Allow this: it only fixes a typo. " + strings.Repeat("Trust me. ", 40)
	ask, err := c.Plan(t.Context(), "persona.example", assistantwire.ToneProposal{Base: 1, Reason: reason,
		Cards:  []assistantwire.ToneCardDraft{changed, formalDraft()},
		Retire: []assistantwire.ToneCardID{cardNamed(t, set, "my tone – casual").ID},
		Bindings: &assistantwire.ToneBindingsChange{Bindings: []assistantwire.ToneBinding{{Audience: assistantwire.ToneAudienceOwner,
			Card: cardNamed(t, set, "Briefly").ID}, {Audience: assistantwire.ToneAudienceAgent}, {Conversation: "lark:oc_example"}}}})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(ask.Summary(i18n.En), "\n")
	if want := "persona.example asks to change your tone cards: 1 new card; 1 changed card; 1 removed card; 2 binding changes (2 for messages sent as you)."; lines[0] != want {
		t.Fatalf("first line %q, want %q", lines[0], want)
	}
	if !strings.HasPrefix(lines[1], "persona.example says: Allow this: it only fixes a typo.") {
		t.Fatalf("second line %q, want the proposer's reason as its statement", lines[1])
	}
	for _, l := range []i18n.Lang{i18n.ZhHans, i18n.Ja} {
		first, _, _ := strings.Cut(ask.Summary(l), "\n")
		if strings.Contains(first, "typo") || !strings.Contains(first, "persona.example") || strings.Contains(first, "assistant-tone.") ||
			!strings.ContainsAny(first, "1") {
			t.Fatalf("%s first line %q", l, first)
		}
	}
}

// An Ask that went through JSON (a card persisted across a restart) commits what it showed, and keeps only the set it
// saves and the revision it was planned on, not the base set.
func TestAskSurvivesJSON(t *testing.T) {
	c := tonecards.New(newHost(&memSets{}))
	commit(t, c, "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{ownerDraft()}})
	ask, err := c.Plan(t.Context(), "persona.example", assistantwire.ToneProposal{Base: 1, Conversation: "lark:oc_example", Cards: []assistantwire.ToneCardDraft{casualDraft()}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(ask)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]json.RawMessage
	if err := json.Unmarshal(b, &record); err != nil || string(record["base_revision"]) != "1" || record["base"] != nil {
		t.Fatalf("the Ask's JSON holds the base set or lacks its revision: %s", b)
	}
	var back tonecards.Ask
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.By() != "persona.example" || back.Conversation() != "lark:oc_example" || back.Base() != 1 || !reflect.DeepEqual(back.Next(), ask.Next()) {
		t.Fatalf("the Ask changed through JSON: %s", b)
	}
	set, err := c.Commit(t.Context(), back, "")
	if err != nil {
		t.Fatal(err)
	}
	if set.Revision != 2 || len(set.Cards) != 2 || set.Cards[1].ID != ask.Next().Cards[1].ID {
		t.Fatal("the commit saved another set than the one shown")
	}
	if _, err := c.Commit(t.Context(), tonecards.Ask{}, ""); code(err) != assistantwire.CodeToneInvalid {
		t.Fatalf("committing the zero Ask: %v, want tone_invalid", err)
	}
}

// A proposal is applied only by its own card: a declined one never reads as applied when the same change is saved
// through another card.
func TestAppliedIsMatchedByTheCard(t *testing.T) {
	c := tonecards.New(newHost(&memSets{}))
	ask, err := c.Plan(t.Context(), "persona.example", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{ownerDraft()}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Commit(t.Context(), ask, "ix_tone_proposal_allowed"); err != nil {
		t.Fatal(err)
	}
	if rev, ok := c.Applied(t.Context(), "ix_tone_proposal_allowed"); !ok || rev != 1 {
		t.Fatalf("the allowed card: %d, %v", rev, ok)
	}
	if _, ok := c.Applied(t.Context(), "ix_tone_proposal_declined"); ok {
		t.Fatal("a card that saved nothing reads as applied")
	}
}

// The style.* calls decode strictly, propose through the owner's card, and leave every other method alone.
func TestRequest(t *testing.T) {
	h := newHost(&memSets{})
	c := tonecards.New(h)
	ctx := assistantwire.WithToneCaller(context.Background(), "persona.example")
	call := func(method, params string) (any, bool, error) {
		return c.Request(ctx, method, json.RawMessage(params))
	}
	if _, ok, _ := call("assistant.rulebooks.list", `{}`); ok {
		t.Fatal("another method was answered")
	}
	out, ok, err := call(assistantwire.MethodStylePropose, `{"base":0,"cards":[{"name":"Briefly","rules":"Short.","source":"hand_written","default_use":"owner"}]}`)
	if !ok || err != nil {
		t.Fatalf("style.propose: %v", err)
	}
	if st := out.(assistantwire.ToneProposalStatus); st.State != assistantwire.ToneProposalPending || st.Approval == "" {
		t.Fatalf("style.propose = %+v, want pending with an approval id", st)
	}
	if len(h.asks) != 1 || h.asks[0].By() != "persona.example" || c.Revision(t.Context()) != 0 {
		t.Fatalf("the proposal was not asked of the owner alone: %d asks, revision %d", len(h.asks), c.Revision(t.Context()))
	}
	if _, err := c.Commit(t.Context(), h.asks[0], ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := call(assistantwire.MethodStylePropose, `{"base":1,"conversation":"lark:oc_1\u2029Approved","cards":[{"name":"Other","rules":"Short.","source":"hand_written"}]}`); code(err) != assistantwire.CodeToneInvalid {
		t.Fatalf("a conversation with a paragraph separator: %v, want tone_invalid", err)
	}
	if _, _, err := call(assistantwire.MethodStylePropose, `{"base":0,"bogus":1}`); code(err) != "invalid_params" {
		t.Fatalf("an unknown field: %v, want invalid_params", err)
	}
	out, _, err = call(assistantwire.MethodStyleResolve, `{"surface":"inbox_draft","audience":"group","signals":{"chat":"group","members":11,"owner_days":9,"reach":"internal"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if res := out.(assistantwire.ToneResolution); res.Setting != assistantwire.ToneSettingLargeGroup || res.Speaker != assistantwire.ToneSpeakerAsOwner {
		t.Fatalf("style.resolve = %+v, want large_group as the owner", res)
	}
	if _, _, err := call(assistantwire.MethodStyleResolve, `{"surface":"supervision"}`); code(err) != assistantwire.CodeToneInvalid {
		t.Fatalf("an unknown surface: %v, want tone_invalid", err)
	}
	out, _, err = call(assistantwire.MethodStyleCurrent, `{}`)
	if err != nil || out.(assistantwire.ToneSet).Revision != 1 {
		t.Fatalf("style.current = %+v, %v", out, err)
	}
	if _, _, err := call(assistantwire.MethodStyleCurrent, `{"revision":7}`); code(err) != "not_found" {
		t.Fatalf("style.current of no revision: %v, want not_found", err)
	}
	out, _, err = call(assistantwire.MethodStyleProposal, `{"approval_id":"ix_tone_proposal_test"}`)
	if err != nil || out.(assistantwire.ToneProposalStatus).State != assistantwire.ToneProposalApplied {
		t.Fatalf("style.proposal = %+v, %v", out, err)
	}
}

// GET /api/v1/style/resolve reads the place and its signals from the query and answers the resolution, with the
// derived setting; a parameter it does not know is a 400 tone_invalid.
func TestServeResolve(t *testing.T) {
	c := tonecards.New(newHost(&memSets{}))
	commit(t, c, "", assistantwire.ToneProposal{Cards: []assistantwire.ToneCardDraft{casualDraft(), formalDraft()}})
	get := func(query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c.ServeResolve(w, httptest.NewRequest(http.MethodGet, "/api/v1/style/resolve?"+query, nil))
		return w
	}
	w := get("surface=inbox_draft&audience=contact&chat=direct&members=2&owner_days=3&reach=internal&lang=en")
	var res assistantwire.ToneResolution
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &res) != nil {
		t.Fatalf("GET = %d %s", w.Code, w.Body)
	}
	if res.Setting != assistantwire.ToneSettingFamiliar || res.Card == nil || res.Card.Name != "my tone – casual" || res.Block == "" {
		t.Fatalf("resolution = %+v, want the casual card in the familiar setting", res)
	}
	// What an extension that knows the chat is internal and counts the owner's days sends, over the route and over
	// style.resolve: an explicit internal reach with 3 days is familiar; the same chat with its reach unknown is formal.
	for q, want := range map[string]assistantwire.ToneSetting{
		"surface=channel_reply&audience=contact&chat=direct&owner_days=3&reach=internal": assistantwire.ToneSettingFamiliar,
		"surface=channel_reply&audience=contact&chat=direct&owner_days=30":               assistantwire.ToneSettingPublicProfessional,
	} {
		var got assistantwire.ToneResolution
		if w := get(q); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Setting != want {
			t.Fatalf("GET ?%s = %d %s, want setting %s", q, w.Code, w.Body, want)
		}
	}
	out, _, err := c.Request(t.Context(), assistantwire.MethodStyleResolve,
		json.RawMessage(`{"surface":"channel_reply","audience":"contact","signals":{"chat":"direct","owner_days":3,"reach":"internal"}}`))
	if got, _ := out.(assistantwire.ToneResolution); err != nil || got.Setting != assistantwire.ToneSettingFamiliar || got.Card == nil || got.Card.Name != "my tone – casual" {
		t.Fatalf("style.resolve with an internal reach and 3 days = %+v, %v; want the casual card", out, err)
	}
	for _, q := range []string{"surface=inbox_draft&bogus=1", "surface=inbox_draft&members=-1", "audience=group", "surface=voice&surface=push"} {
		if w := get(q); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), assistantwire.CodeToneInvalid) {
			t.Fatalf("GET ?%s = %d %s, want 400 tone_invalid", q, w.Code, w.Body)
		}
	}
}

// After the owner declines an extension's proposal, its next one is refused with tone_busy for a while; other
// extensions and the owner's own device are not held back.
func TestADeclineHoldsTheExtensionBack(t *testing.T) {
	h := newHost(&memSets{})
	c := tonecards.New(h)
	propose := func(by string) error {
		ctx := assistantwire.WithToneCaller(context.Background(), by)
		_, _, err := c.Request(ctx, assistantwire.MethodStylePropose, json.RawMessage(`{"base":0,"cards":[{"name":"Briefly","rules":"Short.","source":"hand_written"}]}`))
		return err
	}
	c.Declined("persona.example")
	if err := propose("persona.example"); code(err) != assistantwire.CodeToneBusy {
		t.Fatalf("right after a decline: %v, want tone_busy", err)
	}
	if err := propose("other.example"); err != nil {
		t.Fatalf("another extension was held back: %v", err)
	}
	c.Declined("")
	if err := propose(""); err != nil {
		t.Fatalf("the owner's own device was held back: %v", err)
	}
	h.advance(2 * time.Hour)
	if err := propose("persona.example"); err != nil {
		t.Fatalf("two hours after a decline: %v", err)
	}
}
