package leaderdown

import (
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/convswitch"
	"github.com/nwverse/persona/server/internal/assistant/limitwait"
	"github.com/nwverse/persona/server/internal/db"
)

const (
	returnRepeatWindow = time.Hour
	maxReturnWait      = 6 * time.Hour
	maxReturnRepeats   = 4
)

// SwitchStore is the narrow part of the root logical-switch store the return calculation reads.
type SwitchStore interface {
	ConversationSwitch(ctx context.Context, machine, id, opID string) (*db.ConversationSwitch, error)
}

// ReturnRepeats follows an accepted automatic restore of the same logical conversation and activation. The durable
// operation's update time marks its acceptance, even if it waited for the owner's first input or the manager restarted
// before it recorded the switched outcome.
func ReturnRepeats(ctx context.Context, store SwitchStore, state convswitch.ConversationSwitchState, item convswitch.ConversationSwitchItem, now time.Time) int {
	for _, restore := range slices.Backward(state.Batches) {
		if restore.RestoreOf == "" || !restore.FirstTurn || len(restore.Items) != 1 {
			continue
		}
		returned := restore.Items[0]
		if returned.Outcome != convswitch.Switched || returned.Machine != item.Machine ||
			returned.ConversationID != item.ConversationID || returned.EpochAfter() != item.ExpectedEpoch ||
			returned.Target.Machine != item.Before.Machine || returned.Target.Launcher != item.Before.Launcher {
			continue
		}
		original := slices.IndexFunc(state.Batches, func(batch convswitch.ConversationSwitchBatch) bool {
			return batch.ID == restore.RestoreOf && batch.Fallback != nil && batch.Fallback.RestoreBatch == restore.ID
		})
		if original < 0 {
			return 0
		}
		op, err := store.ConversationSwitch(ctx, returned.Machine, returned.ConversationID, returned.OperationID)
		if err != nil || op == nil || op.Phase != "accepted" || op.UpdatedAt.IsZero() {
			return 0
		}
		if elapsed := now.Sub(op.UpdatedAt); elapsed < 0 || elapsed >= returnRepeatWindow {
			return 0
		}
		previous := state.Batches[original].Fallback.ReturnRepeats
		return min(max(previous, 0), maxReturnRepeats-1) + 1
	}
	return 0
}

// ReturnAt is when the original launcher is rechecked after a limit reset, with the repeat backoff.
func ReturnAt(reset, now time.Time, repeats int) time.Time {
	if repeats <= 0 {
		return limitwait.LimitContinueAt(reset, now)
	}
	wait := min(maxReturnWait, returnRepeatWindow<<min(repeats-1, maxReturnRepeats-1))
	return reset.Add(wait).UTC()
}
