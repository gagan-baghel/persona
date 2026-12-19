package db

import (
	"encoding/json"
	"testing"
	"time"
)

func TestParkWatchLeaseRoundAndApproval(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := d.CreateTodo(ctx, TodoRow{ID: "watch-task", Title: "Monitor build", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	r := ParkWatchRow{TodoID: "watch-task", ParkAt: now, Machine: "computer", Command: "gh run list", Condition: json.RawMessage(`{"trigger":"changed"}`), Until: now.Add(time.Hour), NextAt: now}
	if err := d.PutParkWatch(ctx, r); err != nil {
		t.Fatal(err)
	}
	claimed, err := d.ClaimParkWatches(ctx, now)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim: %v %v", claimed, err)
	}
	if duplicate, err := d.ClaimParkWatches(ctx, now); err != nil || len(duplicate) != 0 {
		t.Fatal("concurrent claim duplicated execution", err)
	}
	// A new manager can reclaim the abandoned lease, while the old result is rejected.
	recovered, err := d.ClaimParkWatches(ctx, now.Add(4*time.Minute))
	if err != nil || len(recovered) != 1 {
		t.Fatal("abandoned lease lost", err)
	}
	old := claimed[0]
	old.Observation = json.RawMessage(`{"baseline":"old"}`)
	old.NextAt = now.Add(5 * time.Minute)
	if changed, err := d.FinishParkWatch(ctx, old); err != nil || changed {
		t.Fatal("old lease overwrote recovered job", err)
	}
	current := recovered[0]
	current.Observation = json.RawMessage(`{"baseline":"new"}`)
	current.NextAt = now.Add(5 * time.Minute)
	current.WakeKey = "hit@hash"
	if changed, err := d.FinishParkWatch(ctx, current); err != nil || !changed {
		t.Fatal("result not persisted", err)
	}
	if err := d.PutParkWatch(ctx, r); err != nil {
		t.Fatal(err)
	}
	again, err := d.ClaimParkWatches(ctx, now.Add(6*time.Minute))
	if err != nil || len(again) != 1 || again[0].WakeKey != "hit@hash" || string(again[0].Observation) != `{"baseline": "new"}` {
		t.Fatalf("restart reset result: %+v %v", again, err)
	}
	if ok, err := d.ControlParkWatch(ctx, r.TodoID, r.ParkAt, true, now); err != nil || !ok {
		t.Fatal("stop failed", err)
	}
	if changed, err := d.FinishParkWatch(ctx, again[0]); err != nil || changed {
		t.Fatal("in-flight result survived stop", err)
	}
	if err := d.ApproveParkWatch(ctx, "computer", "gh run list", "owner-approval", now); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		machine, command string
		want             bool
	}{{"computer", "gh run list", true}, {"other", "gh run list", false}, {"computer", "gh run list ", false}} {
		got, err := d.ParkWatchApproved(ctx, tc.machine, tc.command)
		if err != nil || got != tc.want {
			t.Fatal("approval scope widened", err)
		}
	}
}
