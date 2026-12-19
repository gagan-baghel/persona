package custody

import (
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// ConversationID is a conversation id as custody knows it. The zero ConversationID is no conversation id;
// ParseConversationID never makes one.
type ConversationID struct{ conversation string }

// ParseConversationID is the conversation id raw names; empty text is invalid.
func ParseConversationID(raw string) (out outcome.Of[ConversationID, Fail]) {
	if parts := conversationIDRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(ConversationID{conversation: raw})
}

// conversationIDRule adds what is wrong with raw as a conversation id to parts.
func conversationIDRule(parts []fail.Invalid, raw string) []fail.Invalid {
	return wrong(parts, strings.TrimSpace(raw) != "", "custody.conversation.empty", "conversation")
}

// Wire is the conversation id as the wire carries it. Adapters only.
func (c ConversationID) Wire() string { return c.conversation }

// SpaceID is a space id as custody knows it. The zero SpaceID is no space id; ParseSpaceID never makes one.
type SpaceID struct{ space string }

// ParseSpaceID is the space id raw names; empty text is invalid.
func ParseSpaceID(raw string) (out outcome.Of[SpaceID, Fail]) {
	if parts := spaceIDRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(SpaceID{space: raw})
}

// spaceIDRule adds what is wrong with raw as a space id to parts.
func spaceIDRule(parts []fail.Invalid, raw string) []fail.Invalid {
	return wrong(parts, strings.TrimSpace(raw) != "", "custody.space.empty", "space")
}

// Wire is the space id as the wire carries it. Adapters only.
func (x SpaceID) Wire() string { return x.space }
