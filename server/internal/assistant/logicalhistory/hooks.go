package logicalhistory

import (
	"context"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Logical history's test hooks (#7891): the entry points only the root's integration tests take of the component,
// because they still rewind and read through the whole Service. Each goes when the last root test that uses it moves
// into this package (docs/server/architecture.md "The assistant root package"). The names are the component's own: a
// hook production code could name by accident can never be deleted.

// RewindOn says whether the operator left Assistant conversation rewind and in-place editing on, which the kill-switch
// test reads.
func (c *Component) RewindOn(ctx context.Context) bool { return c.assistantRewindEnabled(ctx) }

// SnapshotBranch saves snap as a pending branch, as a rewind does before it reaches the node.
func (c *Component) SnapshotBranch(ctx context.Context, snap db.ConversationBranchSnapshot) (db.ConversationBranch, error) {
	return c.createPendingBranch(ctx, snap)
}

// CommitPendingBranch commits a pending branch, as a rewind the node carried out does.
func (c *Component) CommitPendingBranch(ctx context.Context, branchID proto.BranchID) (db.ConversationBranch, error) {
	return c.commitBranch(ctx, branchID)
}

// PendingEditGroup is the edit group a send named for machine's session sid, while it is fresh ("": none).
func (c *Component) PendingEditGroup(machine, sid string) proto.BranchGroupID {
	return c.peekEditGroup(machine, sid)
}
