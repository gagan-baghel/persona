package tonecards

import (
	"cmp"
	"context"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// Session is one Persona conversation as the manager knows it when it sends to it: the facts that decide whether its
// system layer carries a tone card (style_instructions, docs/assistant/tone-cards.md) and at which place it speaks.
// Every fact starts unknown, and an unknown fact never gives a card: NewSession(id) alone carries none. The setters
// return a copy.
type Session struct {
	id                                                string
	known, main, guest, background, scheduled, public bool
	slot, snapshot                                    bool // where the caller puts the block (note)
	origin, ref, ext                                  string
	item                                              assistantwire.TonePlace
	first                                             proto.ToneCardRef // the AI twin's first message's card
}

// NewSession is conversation id ("" while it starts, or a warm spare) with every fact unknown.
func NewSession(id string) Session { return Session{id: id} }

// Known: the manager knows it as an assistant conversation (not an Agent's session) and could read its origin.
func (s Session) Known(v bool) Session { s.known = v; return s }

// Main: the main conversation or a direction (leader) chat.
func (s Session) Main(v bool) Session { s.main = v; return s }

// Guest: a guest's conversation, or the guest registry could not be read.
func (s Session) Guest(v bool) Session { s.guest = v; return s }

// Background: the background supervisor or one of its round forks.
func (s Session) Background(v bool) Session { s.background = v; return s }

// Scheduled: a scheduled task's own conversation (a briefing).
func (s Session) Scheduled(v bool) Session { s.scheduled = v; return s }

// Public: this turn answers a public mention on a channel, so it is sent as the owner.
func (s Session) Public(v bool) Session { s.public = v; return s }

// Slot: the caller puts the block SessionBlock returns into the conversation's slot (style_instructions), so that is the
// card what it writes next is written with (Spoken).
func (s Session) Slot(v bool) Session { s.slot = v; return s }

// Snapshot: the caller puts the owner's block into the conversation's live snapshot, which carries it only where the
// owner reads the conversation.
func (s Session) Snapshot(v bool) Session { s.snapshot = v; return s }

// Item is the place the AI twin's Inbox item speaks at (ownerstyle.TonePlace of its target), for an inbox conversation.
func (s Session) Item(p assistantwire.TonePlace) Session { s.item = p; return s }

// First is the card the AI twin's first message carried (InboxAgent.ToneCard; none: none), the one it writes with while
// no override rides its slot.
func (s Session) First(card proto.ToneCardRef) Session { s.first = card; return s }

// Origin is who opened it (proto.Session.Origin), of what (its reference) and the extension whose token opened it.
func (s Session) Origin(origin, ref, ext string) Session {
	s.origin, s.ref, s.ext = origin, ref, ext
	return s
}

// The origins (proto.Session.Origin, assistant/origins.go and recording.go) whose conversations the owner reads. A
// channel's own conversation is not one: one a public mention started answers people as the owner, and nothing kept
// tells it from the owner's own chat on that channel once that turn is over, so it carries no card (fail closed).
var ownerOrigins = map[string]bool{"user": true, "aside": true, "weekly_review": true, "meeting_followup": true}

// place is where the conversation speaks: ok false for one that never carries a card, known false where the manager
// cannot tell (an unknown fact, or a turn answering a public mention, whose message carries its own card so the
// conversation's system layer never flips for one mention). Never: a guest, the background supervisor (its rounds
// too). Then the main and direction chats; an extension's conversation as the owner; then by origin. A task's
// conversation is a briefing only when it runs a scheduled task (the owner-words worker and watch wakes are not);
// spawned, subagent and meeting conversations and every origin not named here never.
func (s Session) place() (p assistantwire.TonePlace, ok, known bool) {
	owner := func(surface assistantwire.ToneSurface) (assistantwire.TonePlace, bool, bool) {
		return assistantwire.TonePlace{Surface: surface, Audience: assistantwire.ToneAudienceOwner, Channel: "app",
			Conversation: assistantwire.ToneConversation(s.id)}, true, true
	}
	// Outward places know no chat shape, members, days or reach here: the derived setting is the most formal one.
	outward := func(surface assistantwire.ToneSurface, channel string) (assistantwire.TonePlace, bool, bool) {
		return assistantwire.TonePlace{Surface: surface, Audience: assistantwire.ToneAudienceGroup, Channel: toneChannel(channel)}, true, true
	}
	switch {
	case !s.known || s.public: // a public turn: the mention's own message carries its card (MentionBlock)
		return p, false, false
	case s.guest || s.background:
		return p, false, true
	case s.main:
		return owner(assistantwire.ToneSurfaceMainChat)
	case s.origin == "lark_agent" || s.origin == "extension" || s.ext != "" && ownerOrigins[s.origin]:
		return outward(assistantwire.ToneSurfaceChannelReply, cmp.Or(s.ext, s.ref))
	case ownerOrigins[s.origin]:
		return owner(assistantwire.ToneSurfaceMainChat)
	case s.origin == "task" && s.scheduled:
		return owner(assistantwire.ToneSurfaceBriefing)
	case s.origin == "inbox" && s.item.Surface != "": // the AI twin writes as the owner, at its item's place
		return s.item, true, true
	case s.origin == "inbox": // its item is no longer known
		return outward(assistantwire.ToneSurfaceInboxDraft, "")
	}
	return p, false, true
}

// SessionBlock is the tone card block session's system layer carries and, for a conversation the owner reads, the same
// block for its live context (owner; "" for the others). carries false leaves the send's key out, so the node keeps
// what it has: nothing was ever saved, the manager cannot tell where the conversation speaks, or a start or warm spare
// that never carries one (it has nothing to clear). A conversation the manager knows never carries one gets "", which
// clears a card it kept from before (a demoted direction chat, a card retired). An owner-facing conversation also writes notification and card text, so push is resolved for the
// same place too: the same card is rendered once saying it covers both (Resolve); no push card leaves the
// conversation's block as it is; a different push card (also when the conversation has none) follows the
// conversation's block, rendered as covering only notification and card text, unless both together pass ToneBlockMost.
// Where the caller puts the block into the prompt (Slot, Snapshot), the conversation's own card is noted as the one it
// writes with (Spoken); a push card is not one: it never covers a message the conversation sends.
func (c *Component) SessionBlock(ctx context.Context, s Session) (block, owner string, carries bool) {
	place, ok, known := s.place()
	if !known || c.Revision(ctx) == 0 { // nothing ever saved; once a set was, an empty one clears with ""
		return "", "", false
	}
	if !ok {
		c.note(ctx, s, proto.ToneCardRef{}, true)
		return "", "", s.id != ""
	}
	res := c.Resolve(ctx, place)
	if s.origin == "inbox" && res.Level != assistantwire.ToneLevelConversation && res.Level != assistantwire.ToneLevelContact {
		// The AI twin's owner samples and knowledge profile come before a card that is not the owner's override of this
		// conversation or person (ownerstyle's chain, in its first message): only that override rides the system layer.
		// The card its first message carried is the one it writes with, again once an override is cleared (First).
		c.note(ctx, s, s.first, false)
		return "", "", true
	}
	c.note(ctx, s, outboundvoice.ToneCardOf(res), res.Speaker == assistantwire.ToneSpeakerPersonaToOwner)
	if res.Speaker != assistantwire.ToneSpeakerPersonaToOwner {
		return res.Block, "", true
	}
	block = res.Block
	if push := c.pushBlock(ctx, place, res); push != "" && utf8.RuneCountInString(block+push)+2 <= assistantwire.ToneBlockMost {
		block = strings.TrimPrefix(block+"\n\n"+push, "\n\n")
	}
	return block, block, true
}

// pushBlock is the push card for place's conversation when it differs from the conversation's own card conv, rendered
// as covering only notification and card text; "" when there is none or it is the same card.
func (c *Component) pushBlock(ctx context.Context, place assistantwire.TonePlace, conv assistantwire.ToneResolution) string {
	place.Surface = assistantwire.ToneSurfacePush
	push := c.Resolve(ctx, place)
	if push.Card == nil || (conv.Card != nil && push.Card.ID == conv.Card.ID) {
		return ""
	}
	lang := place.Lang
	if !lang.Valid() {
		lang = c.host.Lang(ctx)
	}
	return prompts.RenderToneCard(prompts.ToneCard{Lang: string(lang), Assistant: push.AssistantName, Owner: c.host.Owner(ctx),
		Name: push.Card.Name, Rules: push.Card.Rules, Examples: examplesIn(*push.Card, lang), PushOnly: true})
}

// toneChannel is a channel id as a binding names it: Lark's family folded to lark, "" for one a binding cannot name.
func toneChannel(id string) assistantwire.ToneChannel {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "feishu" || strings.HasPrefix(id, "lark") {
		return "lark"
	}
	if id == "" || len(id) > 64 || strings.Trim(id, "abcdefghijklmnopqrstuvwxyz0123456789._-") != "" {
		return ""
	}
	return assistantwire.ToneChannel(id)
}
