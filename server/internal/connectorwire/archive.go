package connectorwire

import (
	"github.com/nwverse/persona/sdk/go/history"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// ChatBatch is one conversation's new messages, oldest first.
type ChatBatch struct {
	// Source is the name the conversation is filed under: "" is the connector's id, else one of its manifest's
	// ArchiveSources (the chat is "<source>-<chat id>").
	Source   string                 `json:"source,omitempty"`
	Chat     kbwire.SourceChat      `json:"chat,omitempty"`
	Messages []kbwire.SourceMessage `json:"messages,omitempty"`
}

const ArchiveMediaMost = history.ArchiveMediaMost

type Media = history.Media
