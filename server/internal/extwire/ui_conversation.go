package extwire

import (
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

const FeatureUIConversation = "extension_ui_conversation_v1"

type UIConversationRef struct {
	Machine wireids.MachineID `json:"mid"`
	Session wireids.SessionID `json:"sid"`
}

type UIConversationStatus string

func (s UIConversationStatus) Valid() bool {
	switch s {
	case "active", "unbound", "replaced", "invalidated", "archived":
		return true
	}
	return false
}

type UIConversationBinding struct {
	Status         UIConversationStatus `json:"status"`
	Revision       int64                `json:"revision"`
	Conversation   *UIConversationRef   `json:"conversation,omitempty"`
	StartAvailable proto.OptionalBool   `json:"start_available,omitzero"`
	TurnID         proto.StartOpID      `json:"turn_id,omitempty"`
}
