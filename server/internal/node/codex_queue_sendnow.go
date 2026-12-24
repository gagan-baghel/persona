package node

import (
	"context"

	"github.com/nwverse/persona/server/internal/node/codexqueue"
)

// codexQueueMaxPages stays as the shared page cap for the node-side queue
// pagers (including the assistant queue reader); the traversal core lives in
// codexqueue.ListAll.
const codexQueueMaxPages = codexqueue.MaxQueuePages

// sendCodexQueuedNow delivers one queued Codex follow-up. The steering,
// paused-start and removal-uncertainty state machine lives in the engine Driver;
// queue page traversal lives in the codexqueue core.
func (n *Node) sendCodexQueuedNow(ctx context.Context, id string) error {
	return n.cdxDriver().SendCodexQueuedNow(ctx, id)
}
