package connectorwire

import "github.com/nwverse/persona/sdk/go/history"

// Importing a conversation's older history into the knowledge base (docs/protocol/connector-protocol.md "History"):
// archive.changes only moves forward from the account's one cursor, so a conversation's past needs a read of its own,
// one conversation and one page at a time, at the pace the source sets. Everything here is read-only.

// Kinds of a conversation offered for history import (HistoryChat.Kind).
const (
	HistoryKindDM       = "dm"
	HistoryKindGroup    = "group"
	HistoryKindBot      = "bot"
	HistoryKindOfficial = "official" // an official or service account's posts
	HistoryKindSystem   = "system"   // the service's own notices
)

// HistoryKinds are every HistoryKind*, in the order the protocol lists them: the kinds the knowledge base's selection
// matches its kind rules on.
var HistoryKinds = []string{HistoryKindDM, HistoryKindGroup, HistoryKindBot, HistoryKindOfficial, HistoryKindSystem}

const HistoryMost = history.HistoryMost

var ErrQuery = history.ErrQuery

type HistoryChat = history.HistoryChat
type HistoryQuery = history.HistoryQuery
type HistoryPage = history.HistoryPage
type Pace = history.Pace
type HistoryAnchorsQuery = history.HistoryAnchorsQuery
type HistoryAnchor = history.HistoryAnchor
type HistoryAnchors = history.HistoryAnchors
