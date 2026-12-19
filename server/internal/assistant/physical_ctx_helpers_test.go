//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// leasedPhysicalForTest is a leased PhysicalCtx for a test that drives logicalPhysical directly, without a store.
func leasedPhysicalForTest(ctx context.Context, epoch int64) PhysicalCtx {
	execCtx, cancel := context.WithCancelCause(ctx)
	h := &heldLease{lease: &db.ConversationLease{ID: "test-lease", Token: "test-token", Epoch: epoch}, ctx: execCtx, cancel: cancel, stop: make(chan struct{}), done: make(chan struct{})}
	h.clock.extend(time.Now())
	return h.physical()
}
