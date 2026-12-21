package history

import (
	"context"
	"strings"
)

// ArchiveSource is a connector whose conversations the knowledge base reads now.
type ArchiveSource struct {
	ID string `json:"id"`
	// FenceVersion identifies the commit protocol required by this source; zero is the legacy protocol.
	FenceVersion int `json:"fence_version,omitempty"`
	// PollMS is how often it wants to be asked (its manifest's Poll); 0: the knowledge base's own default.
	PollMS int64 `json:"poll_ms,omitempty"`
	// Sources are the other names its batches may be filed under: its manifest's ArchiveSources, minus the ids of the
	// other connectors (one connector never writes into another's chats).
	Sources []string `json:"sources,omitempty"`
	// Media: it hands over its messages' attachments (connectors.archive_media).
	Media bool `json:"media,omitempty"`
	// History: it can import a conversation's older history (connectors.history_chats, connectors.history).
	History bool `json:"history,omitempty"`
	// HistoryAnchors: it can search for the owner's messages to read around (connectors.history_anchors).
	HistoryAnchors bool `json:"history_anchors,omitempty"`
	// HistoryLocalAnchors: it supports fast local-only anchor seeding via connectors.history_anchors with fill "local".
	HistoryLocalAnchors bool `json:"history_local_anchors,omitempty"`
	// HistoryPageLimit caps archive.history reads. Zero leaves sizing to the profile.
	HistoryPageLimit int `json:"history_page_limit,omitempty"`
	// HistoryFill is the source's current history read mode, when it reports one (for example "local" or
	// "ephemeral"). A change lets the import try conversations it deferred in the previous mode again.
	HistoryFill string `json:"history_fill,omitempty"`
}

// KBSourceChatID identifies a chat in its connector account, before filing in the knowledge base.
type KBSourceChatID string

// ArchiveMediaMost is the largest attachment archive.media hands over.
const ArchiveMediaMost = 20 << 20

// Media is one media's bytes and what they are.
type Media struct {
	Mime string `json:"mime"`
	Data []byte `json:"data"`
}

type KBHistoryAnchors struct {
	Mine, Mentions int
	Mention        func(SourceMessage) bool
	Excluded       func(SourceMessage) bool
}

type KBHistoryRead struct {
	Source string
	Chat   HistoryChat
	Need   ReadPlan
}

type KBHistoryWindow struct {
	// Download returns bytes only. The host owns attachment paths and publication.
	Download              func(context.Context, string) (Media, error)
	NearMine, NearMention func(SourceMessage) bool
}

// KBHistoryItem is one edit to a listed chat. The host resolves its filing
// and name from the listing. A reset removes only this chat's override.
type KBHistoryItem struct {
	ID                 KBSourceChatID
	Reset, Read, Store bool
	Days               *int
}

type KBHistoryEdit struct {
	Items       []KBHistoryItem
	SetBackDays bool
	BackDays    *int
}

// HistoryImageAllowed checks the payload shared by the resume cache and archive writer.
func HistoryImageAllowed(m Media) bool {
	return len(m.Data) > 0 && len(m.Data) <= ArchiveMediaMost && strings.HasPrefix(strings.ToLower(m.Mime), "image/")
}
