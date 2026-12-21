// Package machinehandoff moves the owner's agents to another of the owner's computers as one background job (POST
// /api/v1/assistant/machine-handoffs, assistantwire.MachineHandoffRequest): it checks the request and the two
// computers, saves the job as a feed item of the main conversation, and its loop moves each agent with the owner's
// to-do handoff, keeping the item's summary up to date until every agent has moved, failed or is unconfirmed. It
// moved out of the root package as one component (docs/server/architecture.md "The assistant root package"): it
// reaches the rest of the assistant only through its Host, and the root reaches it only through its exported names.
// The to-do book, the main conversation and the to-do handoff itself stay in the root.
//
//persona:layer application
package machinehandoff

import (
	"context"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the machine handoff takes from the rest of the assistant (docs/server/architecture.md "The assistant
// root package"): the platform.Base methods it uses (Store, Logf, Device, DeviceList), named here rather than
// embedding the whole base, the routes, the fleet's session rows, the main conversation's feed, and what the root
// keeps of the to-do book and the to-do handoff. The root's machinehandoff_wire.go implements it.
type Host interface {
	// Store is the assistant's durable state; the handoffs run only on one that implements Store.
	Store() platform.Store
	// Logf writes to the assistant's log.
	Logf(format string, args ...any)
	// Device is the computer id names, as the hub lists it; false when the hub has none.
	Device(ctx context.Context, id string) (assistantwire.Device, bool)
	// DeviceList is the owner's computers, as the hub lists them.
	DeviceList(ctx context.Context) []assistantwire.Device
	// SameMachine says whether a and b name one computer.
	SameMachine(a string, b string) bool
	// Handle serves pattern with fn, among the routes the hub relays.
	Handle(pattern string, fn http.HandlerFunc)
	// DecoratedSession is machine's session sid with the assistant's decorations on it; false when there is none.
	DecoratedSession(machine string, sid string) (proto.Session, bool)
	// EnsureTodosLoaded loads the to-do book; its error is the one the route answers with.
	EnsureTodosLoaded(ctx context.Context) error
	// HandoffTodo is the open to-do machine's agent session works on, when a batch move may carry it (that agent is
	// the to-do's only active one): its id and title.
	HandoffTodo(machine string, session string) (id string, title string, ok bool)
	// Main is the owner's main conversation; on a fresh installation it is reserved without sending a turn to its
	// model.
	Main(ctx context.Context) (string, error)
	// AppendFeedItem adds an item of kind to conversation's feed, once per id when once is set: the item, and whether
	// it is new.
	AppendFeedItem(ctx context.Context, id string, once bool, conversation string, kind string, ref string, body any, at time.Time) (assistantwire.FeedItem, bool, error)
	// FeedItem is the feed item id; nil when there is none.
	FeedItem(ctx context.Context, id string) (*assistantwire.FeedItem, error)
	// BroadcastFeedItem tells the apps that item of conversation's feed changed.
	BroadcastFeedItem(ctx context.Context, conversation string, item assistantwire.FeedItem)
	// Wake is the Service's channel that wakes the loop: a send that would block is dropped.
	Wake() chan struct{}
	// HandoffByOp is to-do todoID's handoff of operation operationID; nil when there is none.
	HandoffByOp(ctx context.Context, todoID string, operationID string) (*assistantwire.TodoContextHandoff, error)
	// ExecuteHandoff moves to-do todoID's agent from source to computer target as the owner's handoff of operation
	// opID: the handoff, and the error code it ended with.
	ExecuteHandoff(ctx context.Context, todoID string, opID string, target string, source assistantwire.SessionRef) (*assistantwire.TodoContextHandoff, string, error)
}

// Component is the machine handoff. It holds no state of its own (the loop's wake channel is the Service's, through
// Host.Wake), so the root makes one on each use.
type Component struct {
	host Host
}

// New is the machine handoff on h.
func New(h Host) *Component { return &Component{host: h} }
