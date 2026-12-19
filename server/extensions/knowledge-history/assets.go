package kbhistory

import (
	"context"
	"iter"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

// Assets is bound to one open archive. Only the host can resolve
// a listing, authorize a page or merge it into the owner's day files.
type Assets interface {
	DataDir() string
	Backup(time.Time) (string, error)
	ReadOnly() bool
	Indexed() bool
	Zone() *time.Location
	CutoffFor(days int) time.Time
	ReadStop() (history.KBHistoryStop, bool)
	WriteStop(history.KBHistoryStop) error
	RemoveStop() error
	LoadPlan(source string) (Plan, bool, error)
	Selection() Rules
	HistoryState(id string) (history.HistoryState, bool, error)
	PutHistoryState(id string, state history.HistoryState) error
	HasArchive(id string) bool
	Authorize(context.Context, history.KBHistoryRead) (time.Time, error)
	WriteHistory(context.Context, history.KBHistoryRead, []history.SourceMessage, history.KBHistoryWindow) (int, error)
}

// Plan holds a host-owned listing. A missing listing starts empty.
// Approval and widening always use the host's current rules.
type Plan interface {
	Source() string
	GeneratedAt() time.Time
	ApprovedAt() *time.Time
	ChatCount() int
	Chats() iter.Seq[history.HistoryChat]
	Regenerate([]history.HistoryChat, time.Time) error
	RecordChats([]history.HistoryChat, time.Time) error
	Check() (history.KBHistoryWidening, error)
	RevokeIfWidened() (int, error)
	Review(refreshed bool) (int, error)
	Approve(time.Time) (Rules, error)
}

// Rules answers questions about a snapshot without exposing the
// selection document or accepting retention settings from the caller.
type Rules interface {
	Stopgap() bool
	Need(source string, chat history.HistoryChat) history.ReadPlan
	Anchors(source, filing string) history.KBHistoryAnchors
	BackDays(source string) int
	Item(filing, id string) *history.KBHistoryItem
}
