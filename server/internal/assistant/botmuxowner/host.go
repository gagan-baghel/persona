// Package botmuxowner is the BotMux Owner Union ID (Settings › Agents, docs/integrations/engines.md "botmux"): the id
// the computers' botmux sends speak for when botmux takes actor "owner", kept with the other Agents display settings;
// its read and save, the hub-wide read for a manager that is not the default one, node.configure on each new
// connection and on each change to every computer online, and GET /api/v1/agents/botmux-owner-candidates, the
// suggestions merged from the computers' bots.json. It moved out of the root package as one component
// (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only through its
// Host, and the root reaches it only through its exported names.
//
//persona:layer application
package botmuxowner

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/devices"
)

// Host is what the BotMux Owner Union ID takes from the rest of the assistant: the platform's base (its store keeps the
// id, its AppCall reads the default manager's, its Logf) and its routes, whether the assistant runs a fleet, whether a
// computer still waits to be confirmed, and the calls to the computers' nodes (docs/server/architecture.md "The
// assistant root package"). The root's agents_display.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// FleetOn says whether the assistant runs a fleet; this manager may then be another than the default one, which
	// keeps the hub-wide id.
	FleetOn() bool
	// MachinePending says whether machine waits to be confirmed: it gets nothing of the assistant's.
	MachinePending(ctx context.Context, machine string) bool
	// Nodes are the manager's own connections to the computers; nil when the assistant runs without a fleet.
	Nodes() Nodes
}

// Nodes is what the component reads of the computers and calls on their nodes: every computer, and node.configure or
// botmux.owner_candidates on one.
type Nodes interface {
	List() []devices.Summary
	CallNode(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error)
}

// Component is the BotMux Owner Union ID. Its only state is the lock that serializes the pushes of a change; the id is
// a setting.
type Component struct {
	host            Host
	botmuxOwnerPush botmuxOwnerPush
}

// New is the BotMux Owner Union ID on h.
func New(h Host) *Component { return &Component{host: h} }
