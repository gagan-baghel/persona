package bus

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	DefaultConcurrentRequests = 256
	DefaultPendingCalls       = 512
	DefaultControlReserve     = 32
)

var busControlMethods = []string{
	MethodPing, assistantwire.MethodHello, assistantwire.MethodHealthDeep,
	assistantwire.MethodDebugGoroutineDump,
}

// ApplyLimits configures read/write frame budgets and observe-first peer limits on a bus RPC peer.
func ApplyLimits(p *rpc.Peer, frameBytes int, scope string, logf func(string, ...any)) {
	p.ReadLimit, p.WriteLimit = frameBytes, frameBytes
	p.Limits = rpc.Limits{
		FrameBytes: frameBytes, ConcurrentRequests: DefaultConcurrentRequests, PendingCalls: DefaultPendingCalls,
		ControlReserve: DefaultControlReserve, Mode: rpc.LimitsModeFromEnv(), ControlMethods: busControlMethods,
		OnLimit: rpc.LogLimit("bus:"+scope, logf),
	}
	if logf != nil {
		p.OnWriteRejected = func(kind, op string, size, max int) {
			logf("bus: [%s] rejected outgoing %s %s: %d bytes (limit %d)", scope, kind, op, size, max)
		}
	}
}
