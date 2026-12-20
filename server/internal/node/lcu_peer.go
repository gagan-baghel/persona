package node

// The node-root side of the LCU backend after the CUA/LCU implementation moved to internal/modules/computer-use/
// nodecua. The module owns the stdio MCP session and call translation; the root keeps the per-connection hub peer,
// because confirmation cards go out as computer.elicit on the current connection. n.lcuComputerCall is the same
// delegate plugins.go and builtin_compat.go wire as before, so the lcuCaller parameter and the N-1 routing are
// unchanged.

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/mcpwait"
	"github.com/nwverse/persona/server/internal/node/computerport"
	"github.com/nwverse/persona/server/internal/proto"
)

// elicitLCU asks the hub to show one LCU elicitation on the phone and returns the model's answer. A missing peer or
// a failed call cancels: the node never accepts on the model's behalf.
func (n *Node) elicitLCU(ctx context.Context, conversation string, params json.RawMessage) (map[string]any, error) {
	if n.peer == nil {
		return map[string]any{"action": "cancel"}, nil
	}
	var out map[string]any
	request := map[string]any{"conversation": conversation, "params": json.RawMessage(params)}
	if callID := mcpwait.CallFrom(ctx); proto.ValidMCPWaitCallID(callID) {
		request["call_id"] = callID
	}
	if err := n.peer.Call(ctx, "computer.elicit", request, &out); err != nil {
		return map[string]any{"action": "cancel"}, nil
	}
	return out, nil
}

// lcuComputerCall runs one computer.call on the LCU backend through the module bridge, binding this node's peer for
// elicitation. It is the node's lcuCaller for the built-in dispatch and the plugin host.
func (n *Node) lcuComputerCall(ctx context.Context, params json.RawMessage) (*proto.ComputerResult, error) {
	bridge := cuaBridgeFor(nodeModules())
	if bridge == nil {
		return nil, errCuaUnavailable
	}
	return bridge.LCUCall(ctx, params, n.elicitLCU)
}

// compile-time guard: the root elicit closure is the port's CuaElicit shape.
var _ computerport.CuaElicit = (*Node)(nil).elicitLCU
