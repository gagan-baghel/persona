//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/logicalhistory"
)

// leasedPhysicalForTest is a leased PhysicalCtx for a test that drives logicalPhysical directly, without a store.
func leasedPhysicalForTest(ctx context.Context, epoch int64) PhysicalCtx {
	return leasedPhysical(logicalhistory.NewTestHeldLease(ctx, epoch))
}
