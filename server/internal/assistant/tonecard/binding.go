package tonecard

import (
	"slices"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Scope is the broad part of where a binding applies: a surface, an audience, a channel and a setting, each of which
// may be left open (none) to match any place. The zero Scope is the scope that leaves every part open, a real value.
type Scope struct {
	surface  opt.Option[Surface]
	audience opt.Option[Audience]
	channel  opt.Option[Channel]
	setting  opt.Option[Setting]
}

// NewScope is the scope of its parts; none leaves a part open, and a part holding a zero value (a word the caller did
// not know) is invalid. Every invalid part is reported, in order.
func NewScope(surface opt.Option[Surface], audience opt.Option[Audience], channel opt.Option[Channel],
	setting opt.Option[Setting]) (out outcome.Of[Scope, Fail]) {
	var parts []fail.Invalid
	parts = wrong(parts, surface != opt.Some(Surface{}), "tonecard.scope.unknown_surface", "surface")
	parts = wrong(parts, audience != opt.Some(Audience{}), "tonecard.scope.unknown_audience", "audience")
	parts = wrong(parts, channel != opt.Some(Channel{}), "tonecard.scope.no_channel", "channel")
	parts = wrong(parts, setting != opt.Some(Setting{}), "tonecard.scope.unknown_setting", "setting")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Scope{surface: surface, audience: audience, channel: channel, setting: setting})
}

// Binding puts a card at the places it names: a scope, and at most one of a conversation and a contact. A binding
// with no card is an explicit "no card" that stops less specific bindings.
// The zero Binding is no binding: it names nothing. NewBinding never makes one, and every function handed it raises a
// defect.
type Binding struct {
	scope        Scope
	conversation opt.Option[Conversation]
	contact      opt.Option[Contact]
	card         opt.Option[CardID]
}

// NewBinding is the binding of a scope, a conversation or a contact, and a card (none: no card here). A binding that
// names nothing, names both a conversation and a contact, or names a setting for the owner or an Agent (who have no
// setting) is invalid; every broken rule is reported, in order.
func NewBinding(scope Scope, conversation opt.Option[Conversation], contact opt.Option[Contact],
	card opt.Option[CardID]) (out outcome.Of[Binding, Fail]) {
	b := Binding{scope: scope, conversation: conversation, contact: contact, card: card}
	var parts []fail.Invalid
	parts = wrong(parts, scope != (Scope{}) || !conversation.IsNone() || !contact.IsNone(), "tonecard.binding.empty",
		"binding")
	parts = wrong(parts, conversation.IsNone() || contact.IsNone(), "tonecard.binding.two_targets", "target")
	parts = wrong(parts, scope.setting.IsNone() || scope.audience.IsNone() ||
		scope.audience == opt.Some(AudienceContact()) || scope.audience == opt.Some(AudienceGroup()),
		"tonecard.binding.setting_without_people", "setting")
	parts = wrong(parts, conversation != opt.Some(Conversation{}) && contact != opt.Some(Contact{}) &&
		card != opt.Some(CardID{}), "tonecard.binding.zero_part", "binding")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(b)
}

// BindingVisitor is told every part a binding names; a part it leaves open, and the card of an explicit "no card",
// are not told.
type BindingVisitor interface {
	VisitSurface(surface Surface)
	VisitAudience(audience Audience)
	VisitChannel(channel Channel)
	VisitSetting(setting Setting)
	VisitConversation(conversation Conversation)
	VisitContact(contact Contact)
	VisitCard(card CardID)
}

// Accept tells v every part the binding names; the zero Binding is a defect.
func (b Binding) Accept(v BindingVisitor) {
	b.known("tonecard.Binding.Accept")
	b.scope.surface.Match(v.VisitSurface, func() {})
	b.scope.audience.Match(v.VisitAudience, func() {})
	b.scope.channel.Match(v.VisitChannel, func() {})
	b.scope.setting.Match(v.VisitSetting, func() {})
	b.conversation.Match(v.VisitConversation, func() {})
	b.contact.Match(v.VisitContact, func() {})
	b.card.Match(v.VisitCard, func() {})
}

// Clashes says whether b and o are at the same level and could both match one place, so neither would decide it:
// for every part, one of them leaves it open or both name the same value. The zero Binding is a defect.
func (b Binding) Clashes(o Binding) bool {
	b.known("tonecard.Binding.Clashes")
	o.known("tonecard.Binding.Clashes")
	bs, os := b.scope, o.scope
	return b.level() == o.level() &&
		(bs.surface.IsNone() || os.surface.IsNone() || bs.surface == os.surface) &&
		(bs.audience.IsNone() || os.audience.IsNone() || bs.audience == os.audience) &&
		(bs.channel.IsNone() || os.channel.IsNone() || bs.channel == os.channel) &&
		(bs.setting.IsNone() || os.setting.IsNone() || bs.setting == os.setting) &&
		(b.conversation.IsNone() || o.conversation.IsNone() || b.conversation == o.conversation) &&
		(b.contact.IsNone() || o.contact.IsNone() || b.contact == o.contact)
}

// level is how specific b is: its most specific part decides.
func (b Binding) level() Level {
	switch {
	case !b.conversation.IsNone():
		return LevelConversation()
	case !b.contact.IsNone():
		return LevelContact()
	case !b.scope.setting.IsNone():
		return LevelSetting()
	case !b.scope.channel.IsNone():
		return LevelChannel()
	case !b.scope.surface.IsNone():
		return LevelSurface()
	}
	return LevelAudience()
}

// matches says whether every part b names equals the part of p.
func (b Binding) matches(p Place) bool {
	s := b.scope
	return (s.surface.IsNone() || s.surface == opt.Some(p.surface)) &&
		(s.audience.IsNone() || s.audience == p.audience) &&
		(s.channel.IsNone() || s.channel == p.channel) &&
		(s.setting.IsNone() || s.setting == p.setting) &&
		(b.conversation.IsNone() || b.conversation == p.conversation) &&
		(b.contact.IsNone() || b.contact == p.contact)
}

// known raises a defect for the zero Binding.
func (b Binding) known(op string) {
	if b == (Binding{}) {
		defect.Raise(op, "the zero Binding")
	}
}

// Bindings is every binding of one set, none of which clashes with another, so each place has at most one binding
// per level. The zero Bindings is the set with no binding, a real value: every place resolves to no card.
type Bindings struct{ bindings []Binding }

// NewBindings is the set with no binding.
func NewBindings() Bindings { return Bindings{} }

// NewDefaults is the set the first save starts from: Agents get no card, so briefs and messages for Agents keep
// their wording. A card's default bindings join it through WithDefault.
func NewDefaults() Bindings {
	agents := Binding{scope: Scope{audience: opt.Some(AudienceAgent())}}
	return Bindings{bindings: []Binding{agents}}
}

// With is the set with b after the others, or a conflict when b clashes with a binding it holds. The receiver is
// unchanged; the zero Binding is a defect.
func (bs Bindings) With(b Binding) (out outcome.Of[Bindings, Fail]) {
	b.known("tonecard.Bindings.With")
	for _, held := range bs.bindings {
		if held.Clashes(b) {
			return out.Err(conflict{fail.NewConflict(fail.NewCode("tonecard.bindings.clash"))})
		}
	}
	return out.Ok(Bindings{bindings: append(slices.Clip(bs.bindings), b)})
}

// WithDefault is the set with the default bindings of a card for use: the owner's audience for the owner's use; the
// familiar, large group and public professional settings for the outward use; familiar for the casual one; large
// group and public professional for the formal one. Two cards that claim one default binding conflict. A zero use or
// card is a defect.
func (bs Bindings) WithDefault(use DefaultUse, card CardID) (out outcome.Of[Bindings, Fail]) {
	if use == (DefaultUse{}) {
		defect.Raise("tonecard.Bindings.WithDefault", "the zero DefaultUse")
	}
	if card == (CardID{}) {
		defect.Raise("tonecard.Bindings.WithDefault", "the zero CardID")
	}
	scopes := []Scope{{audience: opt.Some(AudienceOwner())}}
	if use != DefaultUseOwner() {
		scopes = nil
		for _, s := range use.settings() {
			scopes = append(scopes, Scope{setting: opt.Some(s)})
		}
	}
	next := bs
	for _, s := range scopes {
		var f Fail
		next, f = outcome.Unpack(next.With(Binding{scope: s, card: opt.Some(card)}))
		if f != nil {
			return out.Err(f)
		}
	}
	return out.Ok(next)
}

// BindingsVisitor is told every binding of a set, in order.
type BindingsVisitor interface {
	VisitBinding(b Binding)
}

// Accept tells v every binding, in order.
func (bs Bindings) Accept(v BindingsVisitor) {
	for _, b := range bs.bindings {
		v.VisitBinding(b)
	}
}
