// Package tonecards is the assistant's tone cards component (docs/assistant/tone-cards.md): it keeps the current set of
// cards and bindings in memory (rebuilt from Postgres after a restart), resolves the card that speaks at a place and
// renders it inside the core guardrail, plans a proposed change into the owner's confirmation card and commits it once
// the owner allows it, and answers the extensions' style.* calls. It reaches the rest of the assistant only through
// its Host; the root reaches it only through its exported methods.
//
//persona:layer application
package tonecards

import (
	"context"
	"errors"
	"log"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/tonecard"
	"github.com/nwverse/persona/server/internal/assistant/tonecard/tonecardadapt"
	"github.com/nwverse/persona/server/internal/assistant/tonecardstore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Host is what the component takes from the rest of the assistant. The root's rulebooks_wire.go implements it.
type Host interface {
	// Store is where the sets are kept (a tonecardstore.Store); nil before the assistant has a database, when every
	// place resolves to no card and nothing can be saved.
	Store() Sets
	Now() time.Time
	// Owner is the owner's name as prompts call them; "" is the word for "the user".
	Owner(ctx context.Context) string
	// AssistantName is the name the owner gave the assistant; "" is the default name.
	AssistantName(ctx context.Context) string
	// Lang is the owner's language (en, zh-Hans or ja).
	Lang(ctx context.Context) assistantwire.ToneLang
	// AskOwner puts ask on the owner's phone as a confirmation card and returns its id; allowing it calls Commit.
	AskOwner(ctx context.Context, ask Ask) (assistantwire.ToneApprovalID, error)
	// Proposal is where the confirmation card id stands.
	Proposal(ctx context.Context, id assistantwire.ToneApprovalID) (assistantwire.ToneProposalStatus, error)
	// Changed is told the revision a commit made, after the cache holds it.
	Changed(ctx context.Context, rev assistantwire.ToneRevision)
}

// Chats is what the component reads of the chat a place is in, beyond what the caller says (SetChats): the sources the
// owner marked internal and how often the owner writes in a chat. The root's rulebooks_wire.go implements it; without
// one, nothing is filled in and every place resolves with what its caller said.
type Chats interface {
	// InternalSources are the sources (channel or connector ids) the owner said only ever reach people inside their
	// organisation: the internal_sources setting of the extensions they let write tone cards (style.write).
	InternalSources(ctx context.Context) []string
	// OwnerDays is how many distinct days of the last 30 the owner wrote by hand in chat (its shape as the channel said),
	// kept in the knowledge base under any of sources, counted as the owner style chain counts them for a draft; nil
	// when it cannot be read.
	OwnerDays(ctx context.Context, sources []string, chat string, shape assistantwire.ToneChatShape) *int
}

// Sets is the store of every revision: tonecardstore.Store, a fake in tests.
type Sets interface {
	Current(ctx context.Context) (assistantwire.ToneSet, error)
	At(ctx context.Context, rev assistantwire.ToneRevision) (assistantwire.ToneSet, error)
	Save(ctx context.Context, base assistantwire.ToneRevision, next assistantwire.ToneSet, byExtension, reason string, approval assistantwire.ToneApprovalID) (assistantwire.ToneSet, error)
	// SavedBy is the revision the owner's confirmation card approval saved, 0 for none.
	SavedBy(ctx context.Context, approval assistantwire.ToneApprovalID) (assistantwire.ToneRevision, error)
	// CardVersion is the highest version card id had in any revision, 0 when none held it.
	CardVersion(ctx context.Context, id assistantwire.ToneCardID) (assistantwire.ToneCardVersion, error)
}

var _ Sets = (*tonecardstore.Store)(nil)

const (
	// cacheFresh is how long the cached set is used before it is read again, so a save another manager process made
	// arrives within it; a commit here refreshes it at once.
	cacheFresh = time.Minute
	// loadWait bounds one read of the current set.
	loadWait = 2 * time.Second
	// loadRetry is how long after a failed read the next one waits.
	loadRetry = 10 * time.Second
	// declineBackoff is how long after the owner declined an extension's proposal its next one is refused (tone_busy).
	declineBackoff = time.Hour
)

// Component is the tone cards component. Its zero value is not usable; New makes one.
type Component struct {
	host  Host
	chats Chats // nil: none (SetChats)

	mu       sync.Mutex
	set      assistantwire.ToneSet
	bindings tonecard.Bindings // set's, read once per revision (tonecardadapt.Bindings)
	loaded   bool
	loadedAt time.Time
	failedAt time.Time
	loading  chan struct{}        // a read under way, closed when it ends; nil when none is
	declined map[string]time.Time // when the owner last declined each extension's proposal (Declined)
	spoken   map[string]spoken    // the card each conversation's prompt carries (spoken.go)
	ticks    uint64               // the notes taken in spoken, which orders them
}

func New(h Host) *Component { return &Component{host: h, bindings: tonecard.NewBindings()} }

// SetChats gives the component what it reads of a place's chat (Chats). It returns c, so the root sets it where it
// makes the component.
func (c *Component) SetChats(chats Chats) *Component {
	c.chats = chats
	return c
}

// current is the cached set and its bindings. It never fails and never holds anyone up behind the database: a stale set
// is served as it is while one read in the background refreshes it, and a failed read keeps the cached set and is
// logged. Only the first read after a start is waited for (at most loadWait), so the first message after a restart
// does not speak without the owner's card; while it fails, nothing waits again and the empty set answers.
func (c *Component) current(ctx context.Context) (assistantwire.ToneSet, tonecard.Bindings) {
	c.mu.Lock()
	now := c.host.Now()
	if c.loaded && now.Sub(c.loadedAt) < cacheFresh {
		defer c.mu.Unlock()
		return c.set, c.bindings
	}
	first := !c.loaded && c.failedAt.IsZero()
	if store := c.host.Store(); store != nil && c.loading == nil && (c.failedAt.IsZero() || now.Sub(c.failedAt) >= loadRetry) {
		c.loading = make(chan struct{})
		go c.load(context.WithoutCancel(ctx), store, c.loading)
	}
	done, set, bindings := c.loading, c.set, c.bindings
	c.mu.Unlock()
	if !first || done == nil {
		return set, bindings // the cached set as this call found it; the read in the background serves the next ones
	}
	<-done
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.set, c.bindings
}

// load reads the current set into the cache and closes done.
func (c *Component) load(ctx context.Context, store Sets, done chan struct{}) {
	ctx, cancel := context.WithTimeout(ctx, loadWait)
	defer cancel()
	set, err := store.Current(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	defer close(done)
	c.loading = nil
	if err != nil {
		c.failedAt = c.host.Now()
		log.Printf("tone cards: read the current set: %v", err)
		return
	}
	c.keep(set, c.host.Now())
}

// keep caches set and its bindings unless a newer revision is cached already. The caller holds c.mu.
func (c *Component) keep(set assistantwire.ToneSet, now time.Time) {
	if !c.loaded || set.Revision > c.set.Revision || set.Revision == c.set.Revision && !c.parsed(set) {
		c.set, c.bindings = set, tonecardadapt.Bindings(set)
	}
	c.loaded, c.loadedAt, c.failedAt = true, now, time.Time{}
}

// parsed says whether the cached bindings were read from set: the same revision with the same bindings. The caller
// holds c.mu.
func (c *Component) parsed(set assistantwire.ToneSet) bool {
	return slices.Equal(c.set.Bindings, set.Bindings) && slices.EqualFunc(c.set.Cards, set.Cards, func(a, b assistantwire.ToneCard) bool {
		return a.ID == b.ID && a.Version == b.Version
	})
}

// Resolve is the card that speaks at place, rendered inside the guardrail, with the assistant's name. It reads the
// cached set, never fails and never waits long: anything wrong resolves to no card.
func (c *Component) Resolve(ctx context.Context, place assistantwire.TonePlace) assistantwire.ToneResolution {
	set, bindings := c.current(ctx)
	place = c.reached(ctx, place)
	res := tonecardadapt.ResolveIn(set, bindings, place)
	res.AssistantName = c.host.AssistantName(ctx)
	if res.Card == nil {
		return res
	}
	lang := place.Lang
	if !lang.Valid() {
		lang = c.host.Lang(ctx)
	}
	card := prompts.ToneCard{
		Lang:      string(lang),
		AsOwner:   res.Speaker == assistantwire.ToneSpeakerAsOwner,
		Assistant: res.AssistantName,
		Owner:     c.host.Owner(ctx),
		Name:      res.Card.Name,
		Rules:     res.Card.Rules,
		Examples:  examplesIn(*res.Card, lang),
		Push:      coversPush(set, bindings, place, res),
	}
	res.Block = prompts.RenderToneCard(card)
	// The bounds let a full card's examples outgrow a block: the last examples give way first.
	for utf8.RuneCountInString(res.Block) > assistantwire.ToneBlockMost && len(card.Examples) > 0 {
		card.Examples = card.Examples[:len(card.Examples)-1]
		res.Block = prompts.RenderToneCard(card)
	}
	if res.Block == "" {
		res.Card, res.Level = nil, assistantwire.ToneLevelNone
	}
	return res
}

// Declined notes that the owner declined a proposal from extension by: its next proposal within declineBackoff is
// refused with tone_busy. The owner's own device ("") is never held back. It is kept in memory: a restart forgets it.
func (c *Component) Declined(by string) {
	if by == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.declined == nil {
		c.declined = map[string]time.Time{}
	}
	c.declined[by] = c.host.Now()
}

// heldBack is the tone_busy refusal of a proposal from by while the owner's last decline of one is recent, else nil.
func (c *Component) heldBack(by string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if at, ok := c.declined[by]; ok && by != "" && c.host.Now().Sub(at) < declineBackoff {
		return &rpc.Error{Code: assistantwire.CodeToneBusy, Message: "the owner declined a tone card proposal from " + by +
			" a short while ago; propose again later"}
	}
	return nil
}

// examplesIn are the card's examples written in lang (Chinese when lang is unknown).
func examplesIn(card assistantwire.ToneCard, lang assistantwire.ToneLang) []string {
	if !lang.Valid() {
		lang = assistantwire.ToneLangZHHans
	}
	var out []string
	for _, e := range card.Examples {
		if e.Lang == lang {
			out = append(out, e.Text)
		}
	}
	return out
}

// coversPush says whether the card that speaks in a chat with the owner or a briefing also speaks in the
// notification and card text the same conversation writes.
func coversPush(set assistantwire.ToneSet, bindings tonecard.Bindings, place assistantwire.TonePlace, res assistantwire.ToneResolution) bool {
	if place.Surface != assistantwire.ToneSurfaceMainChat && place.Surface != assistantwire.ToneSurfaceBriefing {
		return false
	}
	place.Surface = assistantwire.ToneSurfacePush
	push := tonecardadapt.ResolveIn(set, bindings, place)
	return push.Card != nil && push.Card.ID == res.Card.ID
}

// ProposalStatus is where the owner's confirmation card id of a proposal stands, from its record's status and expiry:
// applied when it saved its change, whatever the card says (a late Allow, a failed finish); pending until it expires;
// expired (or cancelled); failed when the cards changed before the owner allowed it; declined otherwise.
func (c *Component) ProposalStatus(ctx context.Context, id assistantwire.ToneApprovalID, status string, expires time.Time) assistantwire.ToneProposalStatus {
	out := assistantwire.ToneProposalStatus{Approval: id, State: assistantwire.ToneProposalDeclined}
	rev, applied := c.Applied(ctx, id)
	switch late := !c.host.Now().Before(expires); {
	case applied:
		out.State, out.Revision = assistantwire.ToneProposalApplied, rev
	case status == "pending" && !late:
		out.State = assistantwire.ToneProposalPending
	case status == "pending" || status == "expired" || status == "cancelled":
		out.State = assistantwire.ToneProposalExpired
	case status == "failed":
		out.State, out.Reason = assistantwire.ToneProposalFailed, "the tone cards changed before the owner allowed this proposal"
	}
	return out
}

// HasCards says whether the current set holds a card.
func (c *Component) HasCards(ctx context.Context) bool {
	set, _ := c.current(ctx)
	return len(set.Cards) > 0
}

// Revision is the current revision, 0 before the first save.
func (c *Component) Revision(ctx context.Context) assistantwire.ToneRevision {
	set, _ := c.current(ctx)
	return set.Revision
}

// Current is revision rev, or the current one (read afresh) when rev is 0.
func (c *Component) Current(ctx context.Context, rev assistantwire.ToneRevision) (assistantwire.ToneSet, error) {
	store := c.host.Store()
	switch {
	case store == nil:
		return assistantwire.ToneSet{}, errUnavailable()
	case rev < 0:
		return assistantwire.ToneSet{}, toneInvalid("revision must not be negative")
	case rev > 0:
		set, err := store.At(ctx, rev)
		if errors.Is(err, tonecardstore.ErrNotFound) {
			return assistantwire.ToneSet{}, notFound(rev)
		}
		return set, err
	}
	set, err := store.Current(ctx)
	if err != nil {
		return assistantwire.ToneSet{}, err
	}
	c.mu.Lock()
	c.keep(set, c.host.Now())
	c.mu.Unlock()
	return set, nil
}
