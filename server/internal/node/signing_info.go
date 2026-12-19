package node

import (
	"context"

	"github.com/nwverse/persona/server/internal/nodesign"
	"github.com/nwverse/persona/server/internal/proto"
)

// signingProbeFunc is the node.info signing probe seam; tests replace n.signingProbe with a scripted result. The
// default runs nodesign.Probe against the real security/codesign tools (nil off macOS).
type signingProbeFunc func(context.Context, string) *proto.NodeSigning

// signingInfo reports this Mac node's code-signing state for node.info (#21415). It runs the probe at most once per
// Node: Attach builds a fresh Node per hub connection and the running executable does not change inside one
// connection (a deployment handover execs the replacement program in a new process/Node). On non-darwin hosts the
// probe returns nil and node.info omits the field, so older hubs and Linux nodes see no change.
func (n *Node) signingInfo(ctx context.Context) *proto.NodeSigning {
	n.signingOnce.Do(func() {
		probe := n.signingProbe
		if probe == nil {
			probe = nodesign.Probe
		}
		// The probe's own runners bound each security/codesign call; detach from the RPC request context so a
		// cancelled node.info call cannot cache a degraded result for this Node's whole life.
		n.signingResult = probe(context.Background(), n.signingExecutable())
	})
	return n.signingResult
}

// signingExecutable is the program file whose signature the probe inspects: the resolved exe when known, else the
// spelling the process was started as (the update target field uses the same precedence in info).
func (n *Node) signingExecutable() string {
	if n.exe != "" {
		return n.exe
	}
	return n.bin
}
