package tonecards

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/tonecard/tonecardadapt"
	"github.com/nwverse/persona/server/internal/assistant/tonecardstore"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Ask is one planned change: what the owner's confirmation card shows (Summary) and what Commit saves. Plan makes it;
// the zero Ask is no change, and Commit refuses it. It survives a restart as JSON (MarshalJSON): the set it saves and
// the revision it was planned on, so a card the owner answers after one still commits what it showed. The base set
// itself, which Summary and Outward compare with, is not kept: they are read when the card is made.
type Ask struct {
	base         assistantwire.ToneSet
	next         assistantwire.ToneSet
	by           string
	reason       string
	conversation assistantwire.ToneConversation
	rollback     assistantwire.ToneRevision
}

// Base is the revision the change was planned on; Commit is stale unless it is still the current one.
func (a Ask) Base() assistantwire.ToneRevision { return a.base.Revision }

// Next is the set the change saves, as revision Base + 1.
func (a Ask) Next() assistantwire.ToneSet { return a.next }

// By is the extension that proposed the change, "" for the owner's own device.
func (a Ask) By() string { return a.by }

// Reason is why the proposer asks, as it said.
func (a Ask) Reason() string { return a.reason }

// Conversation is the one conversation the owner asked about, "" when the change is not about one.
func (a Ask) Conversation() assistantwire.ToneConversation { return a.conversation }

// askRecord is an Ask as JSON: the base revision and the set it saves, not the base set.
type askRecord struct {
	Base         assistantwire.ToneRevision     `json:"base_revision"`
	Next         assistantwire.ToneSet          `json:"next"`
	By           string                         `json:"by,omitempty"`
	Reason       string                         `json:"reason,omitempty"`
	Conversation assistantwire.ToneConversation `json:"conversation,omitempty"`
	Rollback     assistantwire.ToneRevision     `json:"rollback,omitempty"`
}

func (a Ask) MarshalJSON() ([]byte, error) {
	return json.Marshal(askRecord{Base: a.base.Revision, Next: a.next, By: a.by, Reason: a.reason, Conversation: a.conversation, Rollback: a.rollback})
}

func (a *Ask) UnmarshalJSON(b []byte) error {
	var r askRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	*a = Ask{base: assistantwire.ToneSet{Revision: r.Base}, next: r.Next, by: r.By, reason: r.Reason, conversation: r.Conversation, rollback: r.Rollback}
	return nil
}

// Plan checks proposal p from by (an extension id, "" for the owner's own device) against the current set and makes
// the change the owner is asked to allow: new cards get an id and version 1, a changed card its next version, an
// unchanged one keeps its version; the first save that starts with no bindings and brings none gets the default
// bindings; a rollback makes a new revision equal to the earlier one. Errors are coded tone_conflict (a stale base or
// two bindings that could meet), tone_invalid, or tone_too_large when the owner's card could not show the whole change
// (Summary longer than ToneSummaryMost in any language): nothing is ever cut from what the owner allows.
func (c *Component) Plan(ctx context.Context, by string, p assistantwire.ToneProposal) (Ask, error) {
	store := c.host.Store()
	if store == nil {
		return Ask{}, errUnavailable()
	}
	cur, err := store.Current(ctx)
	if err != nil {
		return Ask{}, err
	}
	if p.Base != cur.Revision {
		return Ask{}, toneConflict("the base revision " + itoa(int64(p.Base)) + " is not the current revision " + itoa(int64(cur.Revision)))
	}
	if utf8.RuneCountInString(p.Reason) > assistantwire.ToneReasonMost {
		return Ask{}, toneInvalid("the reason is longer than " + itoa(assistantwire.ToneReasonMost) + " characters")
	}
	if p.Conversation != "" && !refValid(string(p.Conversation)) {
		return Ask{}, toneInvalid("the conversation reference is not valid")
	}
	ask := Ask{base: cur, by: by, reason: p.Reason, conversation: p.Conversation, rollback: p.RollbackTo}
	if p.RollbackTo != 0 {
		ask.next, err = c.rollback(ctx, store, cur, p)
	} else {
		ask.next, err = edit(cur, p)
	}
	if err != nil {
		return Ask{}, err
	}
	if err := c.freshIDs(ctx, store, cur, p.Cards); err != nil {
		return Ask{}, err
	}
	ask.next.Revision = cur.Revision + 1
	if err := checked(ask.next); err != nil {
		return Ask{}, err
	}
	if sameSet(cur, ask.next) {
		return Ask{}, toneInvalid("the proposal changes nothing")
	}
	if err := ask.showable(); err != nil {
		return Ask{}, err
	}
	return ask, nil
}

// edit applies the cards, retirements and bindings p names to cur.
func edit(cur assistantwire.ToneSet, p assistantwire.ToneProposal) (assistantwire.ToneSet, error) {
	next := assistantwire.ToneSet{Cards: slices.Clone(cur.Cards)}
	for i, id := range p.Retire {
		if slices.Contains(p.Retire[:i], id) {
			return next, toneInvalid("card " + string(id) + " is retired twice")
		}
		k := cardIndex(next.Cards, id)
		if k < 0 {
			return next, toneInvalid("there is no card " + string(id) + " to retire")
		}
		next.Cards = slices.Delete(next.Cards, k, k+1)
	}
	for i, d := range p.Cards {
		card := assistantwire.ToneCard{ID: d.ID, Version: 1, Name: d.Name, Rules: d.Rules, Examples: slices.Clone(d.Examples),
			Voice: d.Voice, Source: d.Source, DefaultUse: d.DefaultUse}
		if d.ID == "" {
			card.ID = newCardID()
			next.Cards = append(next.Cards, card)
			continue
		}
		if slices.ContainsFunc(p.Cards[:i], func(o assistantwire.ToneCardDraft) bool { return o.ID == d.ID }) {
			return next, toneInvalid("card " + string(d.ID) + " is changed twice")
		}
		if slices.Contains(p.Retire, d.ID) {
			return next, toneInvalid("card " + string(d.ID) + " is both changed and retired")
		}
		k := cardIndex(next.Cards, d.ID)
		if k < 0 && cardIndex(cur.Cards, d.ID) < 0 && cardIDValid(d.ID) {
			// A new card under an id the proposer chose, so its bindings can name it in the same proposal; Plan
			// refuses an id an earlier revision used.
			next.Cards = append(next.Cards, card)
			continue
		}
		if k < 0 {
			return next, toneInvalid("there is no card " + string(d.ID) + " to change")
		}
		card.Version = next.Cards[k].Version
		if !sameContent(next.Cards[k], card) {
			card.Version++
		}
		next.Cards[k] = card
	}
	switch {
	case p.Bindings != nil:
		next.Bindings = slices.Clone(p.Bindings.Bindings)
	case len(cur.Bindings) == 0 && len(cur.Cards) == 0 && len(next.Cards) > 0:
		// The first card (no card and no binding before): each card's default use puts it where it is for
		// (tonecardadapt.Defaults). An owner who cleared the bindings of the cards they keep gets no defaults back.
		defaults, err := tonecardadapt.Defaults(next.Cards)
		if err != nil {
			return next, coded(err)
		}
		next.Bindings = defaults
	default:
		// The bindings stay, less those of the cards this change retires.
		for _, b := range cur.Bindings {
			if b.Card == "" || cardIndex(next.Cards, b.Card) >= 0 {
				next.Bindings = append(next.Bindings, b)
			}
		}
	}
	if next.Bindings == nil {
		next.Bindings = []assistantwire.ToneBinding{}
	}
	return next, nil
}

// rollback is a new revision equal to revision p.RollbackTo. A card keeps its current version when its content is
// what it is now, and otherwise takes the next version after the last one it had: versions never go back.
func (c *Component) rollback(ctx context.Context, store Sets, cur assistantwire.ToneSet, p assistantwire.ToneProposal) (assistantwire.ToneSet, error) {
	if len(p.Cards) > 0 || len(p.Retire) > 0 || p.Bindings != nil || p.Conversation != "" {
		return assistantwire.ToneSet{}, toneInvalid("a rollback must come alone")
	}
	if p.RollbackTo < 1 || p.RollbackTo >= cur.Revision {
		return assistantwire.ToneSet{}, toneInvalid("revision " + itoa(int64(p.RollbackTo)) + " is not an earlier revision")
	}
	old, err := store.At(ctx, p.RollbackTo)
	if errors.Is(err, tonecardstore.ErrNotFound) {
		return assistantwire.ToneSet{}, toneInvalid("there is no revision " + itoa(int64(p.RollbackTo)))
	}
	if err != nil {
		return assistantwire.ToneSet{}, err
	}
	next := assistantwire.ToneSet{Cards: slices.Clone(old.Cards), Bindings: slices.Clone(old.Bindings)}
	for i, card := range next.Cards {
		if k := cardIndex(cur.Cards, card.ID); k >= 0 && sameContent(cur.Cards[k], card) {
			next.Cards[i].Version = cur.Cards[k].Version
			continue
		}
		last, err := store.CardVersion(ctx, card.ID) // its last version, also when it was retired since
		if err != nil {
			return assistantwire.ToneSet{}, err
		}
		next.Cards[i].Version = max(last, card.Version) + 1
	}
	if next.Bindings == nil {
		next.Bindings = []assistantwire.ToneBinding{}
	}
	return next, nil
}

// freshIDs refuses a new card under an id the proposer chose that an earlier revision used: its versions would go back.
func (c *Component) freshIDs(ctx context.Context, store Sets, cur assistantwire.ToneSet, drafts []assistantwire.ToneCardDraft) error {
	for _, d := range drafts {
		if d.ID == "" || cardIndex(cur.Cards, d.ID) >= 0 {
			continue
		}
		if last, err := store.CardVersion(ctx, d.ID); err != nil {
			return err
		} else if last > 0 {
			return toneInvalid("card " + string(d.ID) + " was retired; a new card needs a new id")
		}
	}
	return nil
}

// cardIDValid says whether id is a card id: tc_ and 16 lower case hex digits.
func cardIDValid(id assistantwire.ToneCardID) bool {
	s, ok := strings.CutPrefix(string(id), "tc_")
	return ok && len(s) == 16 && !strings.ContainsFunc(s, func(r rune) bool { return (r < '0' || r > '9') && (r < 'a' || r > 'f') })
}

// Commit saves ask as the next revision when its base is still the current one (else tone_conflict), recording
// approval, the owner's confirmation card that allowed it, refreshes the cached set so the next resolution speaks with
// it, and tells the Host. A card that already saved its change (a late Allow, a finish that failed) gets that revision
// again, once.
func (c *Component) Commit(ctx context.Context, ask Ask, approval assistantwire.ToneApprovalID) (assistantwire.ToneSet, error) {
	store := c.host.Store()
	if store == nil {
		return assistantwire.ToneSet{}, errUnavailable()
	}
	if ask.next.Revision == 0 || ask.next.Revision != ask.base.Revision+1 {
		return assistantwire.ToneSet{}, toneInvalid("there is no planned change to save")
	}
	if err := checked(ask.next); err != nil {
		return assistantwire.ToneSet{}, err
	}
	next := ask.next
	next.At = c.host.Now()
	saved, err := store.Save(ctx, ask.base.Revision, next, ask.by, ask.reason, approval)
	if errors.Is(err, tonecardstore.ErrStale) {
		if rev, ok := c.Applied(ctx, approval); ok { // saved before, its card not finished: it stays saved, once
			return store.At(ctx, rev)
		}
		return assistantwire.ToneSet{}, toneConflict("the tone cards changed since this change was prepared")
	}
	if err != nil {
		return assistantwire.ToneSet{}, err
	}
	c.mu.Lock()
	c.keep(saved, c.host.Now())
	c.mu.Unlock()
	c.host.Changed(ctx, saved.Revision)
	return saved, nil
}

// Applied is the revision the owner's confirmation card approval saved, false when it saved none: matched by the card,
// never by content, so a declined proposal never reads as applied because the same change was saved another way.
func (c *Component) Applied(ctx context.Context, approval assistantwire.ToneApprovalID) (assistantwire.ToneRevision, bool) {
	store := c.host.Store()
	if store == nil || approval == "" {
		return 0, false
	}
	rev, err := store.SavedBy(ctx, approval)
	return rev, err == nil && rev > 0
}

// checked is tonecardadapt.Check with its failure coded for the caller.
func checked(set assistantwire.ToneSet) error {
	if err := tonecardadapt.Check(set); err != nil {
		return coded(err)
	}
	return nil
}

func cardIndex(cards []assistantwire.ToneCard, id assistantwire.ToneCardID) int {
	return slices.IndexFunc(cards, func(c assistantwire.ToneCard) bool { return c.ID == id })
}

// sameContent says whether two versions of a card say the same: every field but the id and the version.
func sameContent(a, b assistantwire.ToneCard) bool {
	return a.Name == b.Name && a.Rules == b.Rules && slices.Equal(a.Examples, b.Examples) && a.Voice == b.Voice &&
		a.Source == b.Source && a.DefaultUse == b.DefaultUse
}

// sameSet says whether two sets hold the same card versions and the same bindings in the same order.
func sameSet(a, b assistantwire.ToneSet) bool {
	return slices.EqualFunc(a.Cards, b.Cards, func(x, y assistantwire.ToneCard) bool {
		return x.ID == y.ID && x.Version == y.Version && sameContent(x, y)
	}) && slices.Equal(a.Bindings, b.Bindings)
}

// newCardID is a fresh card id: tc_ and 16 lower case hex digits.
func newCardID() assistantwire.ToneCardID {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return assistantwire.ToneCardID("tc_" + hex.EncodeToString(b[:]))
}

// refValid says whether a channel, conversation or contact reference fits: at most ToneRefMost bytes, valid UTF-8,
// nothing the owner's card would not show (as tonecard's references): no control or format character, line or
// paragraph separator, variation selector or character that draws as blank.
func refValid(s string) bool {
	return s != "" && len(s) <= assistantwire.ToneRefMost && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		switch r {
		case 0x034F, 0x115F, 0x1160, 0x17B4, 0x17B5, 0x2800, 0x3164, 0xFFA0:
			return true
		}
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) || unicode.Is(unicode.Variation_Selector, r)
	})
}
