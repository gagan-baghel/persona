// Package northstar is the assistant's north-star readout (docs/assistant/north-star.md): how often the owner was
// interrupted, and how often the main conversation and the leader conversations could be started or resumed, read
// over what the manager records anyway (the interactions' first-dispatch markers, the work events and the scheduled
// runs). It holds what the manager records for it (a notify_user call, a start or resume of one of those
// conversations, and when recording began), GET /api/v1/assistant/north-star, the briefing's opening lines and the
// `personad assistant north-star` command. It moved out of the root package as one component (#7891): it reaches the
// rest of the assistant only through its Host, and the root reaches it only through its exported methods. The root
// keeps the hub's report of an app's send, which four other parts hear too, the facts a task's run opens with, and the
// command's weekly readout, which counts the to-do, task and supervise records in their own types (northstar_wire.go
// and north_star_weekly.go).
//
//persona:layer application
package northstar

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// Host is what the north star takes from the rest of the assistant: the platform's base and routes, and what it asks
// of the other parts, each the root Service's member it names (docs/server/architecture.md "The assistant root
// package"). The root's northstar_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// Build is this manager's version (Service.build), which a record keeps; "" in tests (2 uses).
	Build() string
	// HistoryTimeout is the root's historyTimeout: how long one read of the roles, or one try at saving when recording
	// began, may take before a record goes on without it (2 uses).
	HistoryTimeout() time.Duration
	// SessionTodo is the id of the to-do machine's session works on (Service.todoOfSession), which a notify_user
	// call's record names (1 uses).
	SessionTodo(ctx context.Context, machine string, session string) (string, bool)
	// StartEventWrite is Service.startEventWrite: a record written in the background, which the Service lets finish
	// before it stops (1 uses).
	StartEventWrite(write func())
	// WorkEvent is Service.workEvent (1 uses).
	WorkEvent(machine string, session string, kind string, detail map[string]any)
	// WorkEventNow is Service.workEventNow: the record written before it returns (1 uses).
	WorkEventNow(ctx context.Context, machine string, session string, kind string, detail map[string]any)
}

// Component is the north star on a Host, with the state the Service held before the move: whether recording's start
// is saved. A Service gets it at its first use (the root's northstar_wire.go).
type Component struct {
	host Host
	// northStarOn: the north star's recording start is saved (RecordingStarted).
	northStarOn atomic.Bool
}

// New is the north star on h.
func New(h Host) *Component { return &Component{host: h} }
