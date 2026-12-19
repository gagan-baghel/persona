// Package sharedresources is the shared resources' lease queue (#13110): a resource many Agents share (a CI runner
// pool) is leased in turn from the manager's resource_leases table, under one advisory lock per resource and with
// fencing tokens in grant order; the external runner's own queue is mirrored from the resource's machine (the node
// calls resource.queue and resource.result); and the routes under /api/v1/resources, the runner tools and a
// refresh every 15 seconds that tells the apps. Session lanes reuse the leases and tokens, with a separate
// sweep for expiry and task-free notifications. It moved out of the root package as one component
// (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only through its
// Host, and the root reaches it only through its exported names.
//
//persona:layer application
package sharedresources

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the shared resources take from the rest of the assistant: the platform's base (its store holds the
// leases, definitions and mirrors), routes, session presence and calls to the resources' machines.
// The root's resource_queue.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// LaneSession returns a live Agent or confirmed absence. A zero row with false
	// means unknown: a missed listing or disconnected computer cannot revoke a slot.
	LaneSession(ctx context.Context, machine, session string) (proto.Session, bool)
	// Nodes calls the nodes of the user's machines; nil when the assistant runs without a fleet.
	Nodes() Nodes
}

// Nodes is what the queue calls on a resource's machine: the runner queue, a run's result or a process check.
type Nodes interface {
	CallNode(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error)
}

// Component is the shared resources. It holds no state of its own (the leases are rows, the definitions and the
// mirrors settings), so the root makes one on each use.
type Component struct {
	host Host
	now  func() time.Time
}

// New is the shared resources on h.
func New(h Host) *Component { return &Component{host: h, now: time.Now} }
