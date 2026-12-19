package db

import (
	"context"
	"encoding/json"
	"testing"
)

// SettleClientOps settles only the unknown receipts of the kinds it is given whose settle names that manager and ref,
// returns each with its to-do, and finds nothing left when told again (#25289).
func TestSettleClientOpsSettlesOnlyItsUnknownReceipts(t *testing.T) {
	d, ctx := open(t), context.Background()
	const ref = "todo_a1@2026-12-07T09:00:00Z"
	settle := func(manager, ref string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"status": 200, "settle": map[string]string{"manager": manager, "ref": ref, "todo": "todo_a1"}})
		return b
	}
	for _, op := range []struct {
		id, kind, state string
		result          json.RawMessage
	}{
		{"00000000-0000-4000-8000-0000000025a1", "todo_answer", "unknown", settle("assistant", ref)}, // settles
		{"00000000-0000-4000-8000-0000000025a2", "todo_route", "unknown", settle("assistant", ref)},  // settles
		{"00000000-0000-4000-8000-0000000025a3", "todo_answer", "done", settle("assistant", ref)},    // settled already
		{"00000000-0000-4000-8000-0000000025a4", "todo_answer", "unknown", settle("another", ref)},   // another manager's
		{"00000000-0000-4000-8000-0000000025a5", "todo_answer", "unknown", settle("assistant", "todo_b2@2026-12-07T09:00:00Z")},
		{"00000000-0000-4000-8000-0000000025a6", "message", "unknown", settle("assistant", ref)}, // not a kind asked for
		{"00000000-0000-4000-8000-0000000025a7", "todo_answer", "unknown", json.RawMessage(`{"status":502}`)},
	} {
		if _, claimed, err := d.BeginClientOp(ctx, ClientOp{ID: op.id, Kind: op.kind, Target: json.RawMessage(`{}`), Digest: "d"}); err != nil || !claimed {
			t.Fatalf("claim %s: %v %v", op.id, claimed, err)
		}
		if err := d.FinishClientOp(ctx, op.id, op.state, op.result); err != nil {
			t.Fatal(err)
		}
	}
	kinds := []string{"todo_answer", "todo_route"}
	settled, err := d.SettleClientOps(ctx, kinds, "assistant", ref, "done")
	if err != nil || len(settled) != 2 {
		t.Fatalf("settled %+v, %v; want the two unknown receipts of assistant's ref", settled, err)
	}
	for _, op := range settled {
		if got, _ := d.ClientOp(ctx, op.ID); op.Todo != "todo_a1" || got == nil || got.State != "done" {
			t.Fatalf("settled %+v: %+v", op, got)
		}
	}
	for _, id := range []string{"00000000-0000-4000-8000-0000000025a4", "00000000-0000-4000-8000-0000000025a5", "00000000-0000-4000-8000-0000000025a6", "00000000-0000-4000-8000-0000000025a7"} {
		if got, _ := d.ClientOp(ctx, id); got == nil || got.State != "unknown" {
			t.Fatalf("%s changed: %+v", id, got)
		}
	}
	if again, err := d.SettleClientOps(ctx, kinds, "assistant", ref, "failed"); err != nil || len(again) != 0 {
		t.Fatalf("told again: %+v, %v", again, err)
	}
}
