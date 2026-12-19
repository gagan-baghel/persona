package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

// ConversationTrayEventType identifies the message that tells a conversation's tray.
type ConversationTrayEventType string

// ConversationTrayChanged is the client message that tells a conversation's tray (#25810, docs/protocol/protocol.md
// "Conversation tray"): sent when its rows or numbers change, to the clients that get the conversation's feed.
const ConversationTrayChanged ConversationTrayEventType = "assistant_tray"

// ConversationTrayEvent carries one conversation's whole tray, as the feed answer's tray has it.
type ConversationTrayEvent struct {
	Type         ConversationTrayEventType `json:"type"`
	Conversation wireids.ConversationID    `json:"conversation"`
	Tray         ConversationTray          `json:"tray"`
}
