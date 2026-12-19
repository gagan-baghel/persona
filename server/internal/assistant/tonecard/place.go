package tonecard

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

// Place is where Persona is about to speak: a surface, and what is known of the audience, the channel, the setting,
// the conversation and the contact. Only words for other people have a setting: a place for the owner or an Agent
// never does, so no setting binding matches it. The zero Place is no place; NewPlace never makes one, and Resolve
// raises a defect on it.
type Place struct {
	surface      Surface
	audience     opt.Option[Audience]
	channel      opt.Option[Channel]
	setting      opt.Option[Setting]
	conversation opt.Option[Conversation]
	contact      opt.Option[Contact]
}

// NewPlace is a place on surface, for an audience and through a channel where they are known. A zero surface, or a
// zero audience or channel, is a defect.
func NewPlace(surface Surface, audience opt.Option[Audience], channel opt.Option[Channel]) Place {
	switch {
	case surface == (Surface{}):
		defect.Raise("tonecard.NewPlace", "the zero Surface")
	case audience == opt.Some(Audience{}):
		defect.Raise("tonecard.NewPlace", "the zero Audience")
	case channel == opt.Some(Channel{}):
		defect.Raise("tonecard.NewPlace", "the zero Channel")
	}
	return Place{surface: surface, audience: audience, channel: channel}
}

// InSetting is p in the setting the caller already knows. A place for the owner or an Agent keeps no setting. A zero
// setting is a defect.
func (p Place) InSetting(s Setting) Place {
	if s == (Setting{}) {
		defect.Raise("tonecard.Place.InSetting", "the zero Setting")
	}
	if p.hasSetting() {
		p.setting = opt.Some(s)
	}
	return p
}

// WithSignals is p in the setting signals derive (DeriveSetting) when p has none yet and its audience is one other
// person or a group; a setting given before stays, and any other place keeps none.
func (p Place) WithSignals(s Signals) Place {
	if p.setting.IsNone() && (p.audience == opt.Some(AudienceContact()) || p.audience == opt.Some(AudienceGroup())) {
		p.setting = opt.Some(DeriveSetting(s))
	}
	return p
}

// InConversation is p in conversation c; the zero Conversation is a defect.
func (p Place) InConversation(c Conversation) Place {
	if c == (Conversation{}) {
		defect.Raise("tonecard.Place.InConversation", "the zero Conversation")
	}
	p.conversation = opt.Some(c)
	return p
}

// WithContact is p speaking to or for contact c; the zero Contact is a defect.
func (p Place) WithContact(c Contact) Place {
	if c == (Contact{}) {
		defect.Raise("tonecard.Place.WithContact", "the zero Contact")
	}
	p.contact = opt.Some(c)
	return p
}

// hasSetting says whether words at p can have a social setting: not where the owner or an Agent reads them.
func (p Place) hasSetting() bool {
	return opt.Fold(p.audience, func(a Audience) bool { return a.outward() }, func() bool { return true })
}

// Resolution is the card that speaks at a place: the level of the binding that decided it, the card (none: no card)
// and the setting the place resolved with (none for the owner and Agents). The zero Resolution is no resolution;
// Resolve never returns one, and Accept raises a defect on it.
type Resolution struct {
	level   Level
	card    opt.Option[CardID]
	setting opt.Option[Setting]
}

// Resolve is the card bs puts at p: the first level, most specific first, with a binding that matches p decides,
// and a binding with no card there stops every less specific one. With no matching binding no card applies. The
// zero Place is a defect.
func Resolve(bs Bindings, p Place) Resolution {
	if p.surface == (Surface{}) {
		defect.Raise("tonecard.Resolve", "the zero Place")
	}
	for _, level := range ladder() {
		for _, b := range bs.bindings {
			if b.level() == level && b.matches(p) {
				return Resolution{level: level, card: b.card, setting: p.setting}
			}
		}
	}
	return Resolution{level: LevelNone(), setting: p.setting}
}

// ResolutionVisitor is told the level that decided, then the setting and the card where there is one.
type ResolutionVisitor interface {
	VisitLevel(level Level)
	VisitSetting(setting Setting)
	VisitCard(card CardID)
}

// Accept tells v the level, then the setting and the card where there is one; the zero Resolution is a defect.
func (r Resolution) Accept(v ResolutionVisitor) {
	if r.level == (Level{}) {
		defect.Raise("tonecard.Resolution.Accept", "the zero Resolution")
	}
	v.VisitLevel(r.level)
	r.setting.Match(v.VisitSetting, func() {})
	r.card.Match(v.VisitCard, func() {})
}
