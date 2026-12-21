package assistantwire

import (
	"context"
	"iter"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// KBHistoryAssets is bound to one open archive. Only the host can resolve
// a listing, authorize a page or merge it into the owner's day files.
type KBHistoryAssets interface {
	DataDir() string
	ReadOnly() bool
	Indexed() bool
	Zone() *time.Location
	CutoffFor(days int) time.Time
	ReadStop() (KBHistoryStop, bool)
	WriteStop(KBHistoryStop) error
	RemoveStop() error
	LoadPlan(source string) (KBHistoryPlan, bool, error)
	Selection() KBHistoryRules
	HistoryState(id string) (kbwire.HistoryState, bool, error)
	PutHistoryState(id string, state kbwire.HistoryState) error
	HasArchive(id string) bool
	Authorize(context.Context, KBHistoryRead) (time.Time, error)
	WriteHistory(context.Context, KBHistoryRead, []kbwire.SourceMessage, KBHistoryWindow) (int, error)
}

// KBHistoryPlan holds a host-owned listing. A missing listing starts empty.
// Approval and widening always use the host's current rules.
type KBHistoryPlan interface {
	Source() string
	GeneratedAt() time.Time
	ApprovedAt() *time.Time
	ChatCount() int
	Chats() iter.Seq[connectorwire.HistoryChat]
	Regenerate([]connectorwire.HistoryChat, time.Time) error
	RecordChats([]connectorwire.HistoryChat, time.Time) error
	Check() (KBHistoryWidening, error)
	RevokeIfWidened() (int, error)
	Review(refreshed bool) (int, error)
	Approve(time.Time) (KBHistoryRules, error)
}

// KBHistoryRules answers questions about a snapshot without exposing the
// selection document or accepting retention settings from the caller.
type KBHistoryRules interface {
	Stopgap() bool
	Need(source string, chat connectorwire.HistoryChat) kbwire.ReadPlan
	Anchors(source, filing string) KBHistoryAnchors
	BackDays(source string) int
	Item(filing, id string) *KBHistoryItem
}

type KBHistoryAnchors = history.KBHistoryAnchors
type KBHistoryRead = history.KBHistoryRead
type KBHistoryWindow = history.KBHistoryWindow
type KBHistoryItem = history.KBHistoryItem
type KBHistoryEdit = history.KBHistoryEdit

// HistoryImageAllowed is the limit shared by the resume cache and the host's writer.
func HistoryImageAllowed(m connectorwire.Media) bool {
	return history.HistoryImageAllowed(m)
}
