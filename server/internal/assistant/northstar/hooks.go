package northstar

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// The north star's test hooks (#7891): the entry points only the root's integration tests take of the component,
// because they still record through the whole Service and read the result back. Each goes when the last root test
// that uses it moves into this package (docs/server/architecture.md "The assistant root package"). The names are the
// component's own: a hook production code could name by accident can never be deleted.

// The records' words the root's tests seed and look for.
const (
	// RecordingStartKey is the setting saying when recording began, which the tests seed or read.
	RecordingStartKey = northStarSinceKey
	// SendEventKind is a start or resume's work event.
	SendEventKind = sendEvent
	// NotifyEventKind is a notify_user call's work event.
	NotifyEventKind = notifyEvent
	// OriginManager is the manager's own send.
	OriginManager = originManager
	// OriginAppOps is an app message the hub's client_ops kept from before recording began.
	OriginAppOps = originAppOps
	// OriginScheduledRun is a scheduled run from before recording began.
	OriginScheduledRun = originScheduledRun
	// CategoryAskUser is an ask_user interruption.
	CategoryAskUser = nsAskUser
	// CategoryActionCard is an action card's interruption.
	CategoryActionCard = nsActionCard
	// CategoryNotifyUser is a notify_user interruption.
	CategoryNotifyUser = nsNotifyUser
	// CategoryAuthorization is an authorization's interruption.
	CategoryAuthorization = nsAuthorization
	// FromDot is an interruption from the main conversation or a leader conversation.
	FromDot = nsFromDot
	// FromOtherSession is an interruption from any other conversation.
	FromOtherSession = nsFromSession
)

// RecordingStart is the setting under RecordingStartKey.
type RecordingStart = northStarSince

// ReadoutQuery is what ReadQuery reads.
type ReadoutQuery = northStarQuery

// SendAttempt is one start or resume a ReadoutQuery adds (Extra), as the command does for the hub's client_ops.
type SendAttempt = nsAttempt

// ReadQuery is the readout of q from st, without a Component.
func ReadQuery(ctx context.Context, st ReadoutStore, q ReadoutQuery) (Readout, error) {
	return readNorthStar(ctx, st, q)
}

// CommandDay is the command's readout of the day date (today when "") from the manager's and the hub's databases.
func CommandDay(ctx context.Context, manager, hub *db.DB, date, split, tz string, now time.Time) (Readout, error) {
	return northStarCommand(ctx, manager, hub, date, split, tz, now)
}

// TodayBrief is a briefing's opening with today's readout alone, as if yesterday's could not be read.
func TodayBrief(today Readout) Brief { return Brief{Today: today, todayOK: true} }

// ReadWindow is the readout from since to until on the Service's database, as GET /api/v1/assistant/north-star reads
// it.
func (c *Component) ReadWindow(ctx context.Context, since, until, split time.Time, loc *time.Location, syncAt time.Time) (Readout, error) {
	return c.northStarAt(ctx, since, until, split, loc, syncAt)
}

// RecordingStartSaved marks recording's start saved, so a record does not try to save it first.
func (c *Component) RecordingStartSaved() { c.northStarOn.Store(true) }
