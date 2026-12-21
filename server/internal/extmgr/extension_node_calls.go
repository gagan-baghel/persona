package extmgr

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A program on a computer calling the hub (plugin.node.hub_call, docs/extensions/extensions.md "Programs running on
// computers"). It has no hub_api and no token: its node relays the call on its own connection, so the machine is the
// one the request came in on, never something the program says. The hub routes it through nodecallback.Router using
// the shared closed-set policy, host-bound identity/revision/lease checks, and scope-before-params enforcement:
//
//   - legacy knowledge-base calls remain enabled with unchanged wire format and scopes;
//   - v1 NodeSafe storage calls (storage.get, storage.list, storage.transaction) stay off by default until opted in;
//   - credential broker, cross-extension, other-machine, and agent-control methods are never NodeSafe.

// NodeProgramHubCall answers a node's plugin.node.hub_call from machineID's connection.
func (h *Manager) NodeProgramHubCall(ctx context.Context, machineID string, raw json.RawMessage) (any, error) {
	var p proto.PluginNodeHubCall
	if err := json.Unmarshal(raw, &p); err != nil || p.ID == "" || p.Method == "" {
		return nil, &rpc.Error{Code: "invalid_params", Message: "plugin.node.hub_call: id and method"}
	}
	return h.routeNodeProgramHubCall(ctx, machineID, p)
}
