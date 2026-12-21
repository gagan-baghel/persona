package supervisors

import (
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// SeatConversationID is a conversation id as supervisors knows it. The zero SeatConversationID is no conversation id;
// ParseSeatConversationID never makes one.
type SeatConversationID struct{ seatConversation string }

// ParseSeatConversationID is the conversation id raw names; empty text is invalid.
func ParseSeatConversationID(raw string) (out outcome.Of[SeatConversationID, Fail]) {
	if parts := seatConversationIDRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(SeatConversationID{seatConversation: raw})
}

// seatConversationIDRule adds what is wrong with raw as a conversation id to parts.
func seatConversationIDRule(parts []fail.Invalid, raw string) []fail.Invalid {
	return wrong(parts, raw != "" && strings.IndexFunc(raw, unicode.IsSpace) < 0, "supervisors.conversation.empty", "conversation")
}

// Wire is the conversation id as the wire carries it. Adapters only.
func (c SeatConversationID) Wire() string { return c.seatConversation }
