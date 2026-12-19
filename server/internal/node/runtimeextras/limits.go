package runtimeextras

import (
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/rpc"
)

var (
	nodeControlMethods    = []string{"node.info", "engine.use"}
	runtimeControlMethods = []string{"runtime.ping", "runtime.hello", "ping"}
)

// ApplyNodeLimits configures observe-first peer budgets on the node side of the manager↔node link.
func ApplyNodeLimits(p *rpc.Peer, logf func(string, ...any)) {
	p.ReadLimit = nodeproto.RPCReadLimit
	p.Limits = rpc.Limits{
		FrameBytes: nodeproto.RPCReadLimit, ConcurrentRequests: 128, PendingCalls: 256, ControlReserve: 16,
		Mode: rpc.LimitsModeFromEnv(), ControlMethods: nodeControlMethods, OnLimit: rpc.LogLimit("node", logf),
	}
}

// ApplyRuntimeLimits configures observe-first peer budgets on runtime.sock and daemon links.
func ApplyRuntimeLimits(p *rpc.Peer, scope string, logf func(string, ...any)) {
	p.Limits = rpc.Limits{
		FrameBytes: 64 << 20, ConcurrentRequests: 64, PendingCalls: 128, ControlReserve: 16,
		Mode: rpc.LimitsModeFromEnv(), ControlMethods: runtimeControlMethods, OnLimit: rpc.LogLimit(scope, logf),
	}
}
