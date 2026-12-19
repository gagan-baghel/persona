package node

import (
	"context"
	"encoding/json"

	rq "github.com/nwverse/persona/server/internal/resourcequeue"
)

func init() {
	nodeRPC("resource.queue", (*Node).resourceQueue)
	nodeRPC("resource.result", (*Node).resourceResult)
	nodeRPC("resource.process", (*Node).resourceProcess)
}

func (n *Node) resourceQueue(ctx context.Context, raw json.RawMessage) (any, error) {
	return rq.ReadMirror(ctx, "resource.queue", raw)
}

func (n *Node) resourceResult(ctx context.Context, raw json.RawMessage) (any, error) {
	return rq.ReadMirror(ctx, "resource.result", raw)
}

func (n *Node) resourceProcess(ctx context.Context, raw json.RawMessage) (any, error) {
	return rq.ProbeProcess(raw, func(pid int) string {
		return n.a2aAgentCallerCtx(ctx, pid, parentPID, sockRequest{}, "")
	}, procGone)
}
