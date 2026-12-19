package nodegraph

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/nodegraphwire"
)

// Type aliases to nodegraphwire so callers and domainrules share pure contract types with zero app-exported-record/app-named-primitive overhead.
type (
	NodeKind       = nodegraphwire.NodeKind
	ScopeID        = nodegraphwire.ScopeID
	EntityID       = nodegraphwire.EntityID
	ConnectionID   = nodegraphwire.ConnectionID
	EventID        = nodegraphwire.EventID
	NodeID         = nodegraphwire.NodeID
	NodeState      = nodegraphwire.NodeState
	ConnectionKind = nodegraphwire.ConnectionKind
	Perm           = nodegraphwire.Perm
	EdgeSource     = nodegraphwire.EdgeSource
	Action         = nodegraphwire.Action
	EventKind      = nodegraphwire.EventKind
	Node           = nodegraphwire.Node
	Connection     = nodegraphwire.Connection
	Decision       = nodegraphwire.Decision
	Event          = nodegraphwire.Event
	NodeFilter     = nodegraphwire.NodeFilter
	ConnFilter     = nodegraphwire.ConnFilter
	NodeDecoration = nodegraphwire.NodeDecoration
)

// Reader provides read-only queries, authorization evaluation, and node decoration over the graph.
type Reader interface {
	GetNode(ctx context.Context, id nodegraphwire.NodeID) (*nodegraphwire.Node, error)
	ListNodes(ctx context.Context, filter nodegraphwire.NodeFilter) ([]nodegraphwire.Node, error)
	ListConnections(ctx context.Context, filter nodegraphwire.ConnFilter) ([]nodegraphwire.Connection, error)
	Can(ctx context.Context, src, dst nodegraphwire.NodeID, action nodegraphwire.Action) (nodegraphwire.Decision, error)
	Decorate(ctx context.Context, ids []nodegraphwire.NodeID) (map[nodegraphwire.NodeID][]nodegraphwire.NodeDecoration, error)
}

// Writer mutates nodes and connections and emits graph events.
type Writer interface {
	UpsertNode(ctx context.Context, node nodegraphwire.Node) (nodegraphwire.Node, error)
	PutConnection(ctx context.Context, conn nodegraphwire.Connection) (nodegraphwire.Connection, error)
	RemoveConnection(ctx context.Context, id nodegraphwire.ConnectionID) error
	RemoveConnections(ctx context.Context, filter nodegraphwire.ConnFilter) error
	Emit(ctx context.Context, ev nodegraphwire.Event)
}

// Port is the full L0 graph interface consumed by assistant components.
type Port interface {
	Reader
	Writer
}

// Constraint validates connection puts and removals before they are committed.
type Constraint interface {
	Kinds() []nodegraphwire.ConnectionKind
	ValidatePut(ctx context.Context, g Reader, next nodegraphwire.Connection) error
	ValidateRemove(ctx context.Context, g Reader, prev nodegraphwire.Connection) error
}

// PolicyHook evaluates graph authorization queries for the actions it declares.
type PolicyHook interface {
	Actions() []nodegraphwire.Action
	Evaluate(ctx context.Context, g Reader, src, dst nodegraphwire.NodeID, action nodegraphwire.Action) (nodegraphwire.Decision, bool, error)
}

// Subscriber receives asynchronous or synchronous notifications of committed graph events.
type Subscriber interface {
	Name() string
	OnGraphEvent(ctx context.Context, ev nodegraphwire.Event)
}

// Decorator attaches typed component-owned annotations to graph nodes.
type Decorator interface {
	Key() string
	DecorateNodes(ctx context.Context, ids []nodegraphwire.NodeID) (map[nodegraphwire.NodeID]json.RawMessage, error)
}

// HookSink registers seam-collected graph hooks onto a graph implementation.
type HookSink interface {
	RegisterConstraint(c Constraint)
	RegisterSubscriber(s Subscriber)
	RegisterDecorator(d Decorator)
	RegisterPolicyHook(p PolicyHook)
}
