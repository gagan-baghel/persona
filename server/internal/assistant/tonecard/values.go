package tonecard

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// refMost is the most bytes a channel, conversation, contact or card reference may hold.
const refMost = 256

// channelMost is the most bytes a channel token may hold.
const channelMost = 64

// Channel is the channel a message goes through: app, voice, lark, mail, or a connector's or extension's channel id.
// The zero Channel is no channel; ParseChannel never makes one.
type Channel struct{ channel string }

// ParseChannel is the channel raw names: 1 to 64 lower case letters, digits, '.', '_' or '-'.
func ParseChannel(raw string) (out outcome.Of[Channel, Fail]) {
	if parts := channelRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Channel{channel: raw})
}

// channelRule adds what is wrong with raw as a channel to parts.
func channelRule(parts []fail.Invalid, raw string) []fail.Invalid {
	ok := raw != "" && len(raw) <= channelMost && strings.Trim(raw, "abcdefghijklmnopqrstuvwxyz0123456789._-") == ""
	return wrong(parts, ok, "tonecard.channel.bad", "channel")
}

// Wire is the channel as the wire carries it. Adapters only.
func (c Channel) Wire() string { return c.channel }

// Conversation is one conversation a binding singles out: a Persona session id, or a chat on a channel. It is opaque
// here. The zero Conversation is no conversation; ParseConversation never makes one.
type Conversation struct{ conversation string }

// ParseConversation is the conversation raw names: text of at most 256 bytes with nothing unseen in it (unseen).
func ParseConversation(raw string) (out outcome.Of[Conversation, Fail]) {
	if parts := refRule(nil, raw, "tonecard.conversation", "conversation"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Conversation{conversation: raw})
}

// Wire is the conversation as the wire carries it. Adapters only.
func (c Conversation) Wire() string { return c.conversation }

// Contact is one person a binding singles out, on a channel. It is opaque here. The zero Contact is no contact;
// ParseContact never makes one.
type Contact struct{ contact string }

// ParseContact is the contact raw names: text of at most 256 bytes with nothing unseen in it (unseen).
func ParseContact(raw string) (out outcome.Of[Contact, Fail]) {
	if parts := refRule(nil, raw, "tonecard.contact", "contact"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Contact{contact: raw})
}

// Wire is the contact as the wire carries it. Adapters only.
func (c Contact) Wire() string { return c.contact }

// CardID is one card, the same across its versions. The zero CardID is no card; ParseCardID never makes one.
type CardID struct{ card string }

// ParseCardID is the card raw names: text of at most 256 bytes with nothing unseen in it (unseen).
func ParseCardID(raw string) (out outcome.Of[CardID, Fail]) {
	if parts := refRule(nil, raw, "tonecard.card", "card"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(CardID{card: raw})
}

// Wire is the card id as the wire carries it. Adapters only.
func (c CardID) Wire() string { return c.card }

// refRule adds what is wrong with raw as an opaque reference to parts: blank, longer than refMost bytes, not UTF-8,
// or holding a control character.
func refRule(parts []fail.Invalid, raw, code, part string) []fail.Invalid {
	parts = wrong(parts, strings.TrimSpace(raw) != "", code+".empty", part)
	parts = wrong(parts, len(raw) <= refMost, code+".long", part)
	clean := utf8.ValidString(raw) && strings.IndexFunc(raw, unseen) < 0
	return wrong(parts, clean, code+".control", part)
}

// unseen says whether r is a character a reference may not hold, because the owner's confirmation card shows references
// as they are: a control or format character, a line or paragraph separator, a variation selector, or a character
// that draws as blank (the Hangul fillers, the braille blank, the combining grapheme joiner, the Khmer inherent vowels).
func unseen(r rune) bool {
	switch r {
	case 0x034F, 0x115F, 0x1160, 0x17B4, 0x17B5, 0x2800, 0x3164, 0xFFA0:
		return true
	}
	return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) || unicode.Is(unicode.Variation_Selector, r)
}

// Members counts a chat's members, the owner included. The zero Members is no count; ParseMembers never makes one.
type Members struct{ members int }

// ParseMembers is the count raw holds; less than one is invalid.
func ParseMembers(raw int) (out outcome.Of[Members, Fail]) {
	if raw < 1 {
		return out.Err(invalidParts(wrong(nil, false, "tonecard.members.not_positive", "members")))
	}
	return out.Ok(Members{members: raw})
}

// OwnerDays counts the distinct days in the last 30 on which the owner wrote in a chat. The zero OwnerDays is no day,
// a real count: ParseOwnerDays returns it for 0.
type OwnerDays struct{ ownerDays int }

// ownerDaysWindow is the days OwnerDays counts over.
const ownerDaysWindow = 30

// ParseOwnerDays is the count raw holds; less than 0 or more than 30 is invalid.
func ParseOwnerDays(raw int) (out outcome.Of[OwnerDays, Fail]) {
	if raw < 0 || raw > ownerDaysWindow {
		return out.Err(invalidParts(wrong(nil, false, "tonecard.days.out_of_range", "days")))
	}
	return out.Ok(OwnerDays{ownerDays: raw})
}
