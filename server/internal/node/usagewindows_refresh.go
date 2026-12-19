package node

import (
	"context"
	"fmt"

	"github.com/nwverse/persona/server/internal/proto"
)

// usage.windows.refresh: Refresh now in the web's usage dialog (docs/server/usage-windows.md "Refresh now"). The
// manager asks it of every online computer instead of usage.windows. The node runs one manual polling round (bypassing
// Antigravity wrapper backoff/interval throttling and re-verifying cached wrapper identities) and answers the new
// snapshot. A node that does not know the method answers "unknown method", and the manager reads its kept snapshot
// instead.
func init() { nodeRPC("usage.windows.refresh", (*Node).usageWindowsRefresh) }

func (n *Node) usageWindowsRefresh(ctx context.Context, _ struct{}) (proto.UsageSnapshot, error) {
	st := &n.usageWin
	st.mu.Lock()
	off := st.off
	st.mu.Unlock()
	if off {
		return n.usageSnapshot(), nil
	}
	n.refreshUsageWindowsMode(ctx, usageRefreshManual)
	if err := ctx.Err(); err != nil { // the round was dropped: nothing new to answer
		return proto.UsageSnapshot{}, fmt.Errorf("usage windows refresh: %w", err)
	}
	return n.usageSnapshot(), nil
}
