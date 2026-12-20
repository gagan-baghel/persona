package leaderdown

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/convswitch"
	"github.com/nwverse/persona/server/internal/assistant/limitwait"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/db"
)

type returnStore struct{ op *db.ConversationSwitch }

func (s returnStore) ConversationSwitch(context.Context, string, string, string) (*db.ConversationSwitch, error) {
	return s.op, nil
}

// TestReturnCooldown is the return-repeat/backoff table moved from the assistant root when ReturnRepeats/ReturnAt
// moved into this component; it keeps the root ratchet from gaining test lines.
func TestReturnCooldown(t *testing.T) {
	ctx := context.Background()
	accepted := time.Date(2026, time.January, 1, 10, 0, 0, 0, time.UTC)
	current := models.ConversationExecution{Machine: "server", Launcher: "sub"}
	restored := convswitch.ConversationSwitchItem{
		Machine: "server", ConversationID: "main-chat", ExpectedEpoch: 5,
		Target: current, OperationID: "return-operation", Outcome: convswitch.Switched,
	}
	next := convswitch.ConversationSwitchItem{Machine: "server", ConversationID: "main-chat", ExpectedEpoch: 6, Before: current}
	for _, tc := range []struct {
		name    string
		prior   int
		elapsed time.Duration
		change  func(*convswitch.ConversationSwitchItem, *convswitch.ConversationSwitchBatch, *db.ConversationSwitch)
		want    int
		wait    time.Duration
	}{
		{name: "first repeat", elapsed: 3 * time.Minute, want: 1, wait: time.Hour},
		{name: "second repeat after a restart", prior: 1, elapsed: time.Minute, want: 2, wait: 2 * time.Hour},
		{name: "third repeat", prior: 2, elapsed: time.Minute, want: 3, wait: 4 * time.Hour},
		{name: "six hour ceiling", prior: 4, elapsed: time.Minute, want: 4, wait: 6 * time.Hour},
		{name: "hour on original launcher resets count", prior: 3, elapsed: time.Hour},
		{name: "clock before the operation", prior: 3, elapsed: -time.Minute},
		{name: "new owner choice retired that activation", prior: 1, elapsed: time.Minute, change: func(next *convswitch.ConversationSwitchItem, _ *convswitch.ConversationSwitchBatch, _ *db.ConversationSwitch) {
			next.ExpectedEpoch++
		}},
		{name: "other launcher", prior: 1, elapsed: time.Minute, change: func(next *convswitch.ConversationSwitchItem, _ *convswitch.ConversationSwitchBatch, _ *db.ConversationSwitch) {
			next.Before.Launcher = "another"
		}},
		{name: "manual restore", prior: 1, elapsed: time.Minute, change: func(_ *convswitch.ConversationSwitchItem, restore *convswitch.ConversationSwitchBatch, _ *db.ConversationSwitch) {
			restore.FirstTurn = false
		}},
		{name: "without first delivery", prior: 1, elapsed: time.Minute, change: func(_ *convswitch.ConversationSwitchItem, _ *convswitch.ConversationSwitchBatch, op *db.ConversationSwitch) {
			op.Phase = "active"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fallback := convswitch.ConversationSwitchBatch{ID: "fallback", Fallback: &convswitch.ConversationSwitchFallback{
				Done: true, RestoreBatch: "restore", ReturnRepeats: tc.prior,
			}}
			restore := convswitch.ConversationSwitchBatch{ID: "restore", RestoreOf: fallback.ID, FirstTurn: true,
				CreatedAt: accepted.Add(-90 * time.Minute), Items: []convswitch.ConversationSwitchItem{restored}}
			item, operation := next, db.ConversationSwitch{Phase: "accepted", UpdatedAt: accepted}
			if tc.change != nil {
				tc.change(&item, &restore, &operation)
			}
			raw, err := json.Marshal(convswitch.ConversationSwitchState{Batches: []convswitch.ConversationSwitchBatch{fallback, restore}})
			if err != nil {
				t.Fatal(err)
			}
			var state convswitch.ConversationSwitchState
			if err := json.Unmarshal(raw, &state); err != nil {
				t.Fatal(err)
			}
			now := accepted.Add(tc.elapsed)
			got := ReturnRepeats(ctx, returnStore{op: &operation}, state, item, now)
			if got != tc.want {
				t.Fatalf("repeats = %d, want %d", got, tc.want)
			}
			reset := now.Add(time.Hour)
			wait := ReturnAt(reset, now, got).Sub(reset)
			if tc.wait != 0 && wait != tc.wait {
				t.Fatalf("wait = %v, want %v", wait, tc.wait)
			}
			if tc.wait == 0 && (wait < limitwait.LimitContinueAfter || wait >= limitwait.LimitContinueAfter+limitwait.LimitContinueSpread) {
				t.Fatalf("ordinary return wait = %v", wait)
			}
		})
	}
}
