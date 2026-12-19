package db

import (
	"context"
	"encoding/json"
	"testing"
)

// A slot switch behind the hub edge: the next hub's start makes the receipts still pending unknown, while the slot
// switched away from is still finishing one of them. Its outcome is written all the same, so a retry reads it instead
// of unknown for good; a receipt the executor finished as unknown itself, or finished already, is left as it is.
func TestClientOpFinishedAfterTheNextHubRecoveredIt(t *testing.T) {
	d, ctx := open(t), context.Background()
	begin := func(id string) {
		t.Helper()
		if _, claimed, err := d.BeginClientOp(ctx, ClientOp{ID: id, Kind: "message", Target: json.RawMessage(`{}`), Digest: "d"}); err != nil || !claimed {
			t.Fatalf("claim %s: %v %v", id, claimed, err)
		}
	}
	state := func(id string) *ClientOp {
		t.Helper()
		op, err := d.ClientOp(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return op
	}
	const late, forgotten, final = "00000000-0000-4000-8000-0000000000a1", "00000000-0000-4000-8000-0000000000a2", "00000000-0000-4000-8000-0000000000a3"
	for _, id := range []string{late, forgotten, final} {
		begin(id)
	}
	// The executor of final finished it as unknown itself (its answer said delivery is unknown), with a result.
	if err := d.FinishClientOp(ctx, final, "unknown", json.RawMessage(`{"status":202,"body":"e30="}`)); err != nil {
		t.Fatal(err)
	}
	if err := d.RecoverClientOps(ctx); err != nil { // the next slot starts
		t.Fatal(err)
	}
	if op := state(late); op.State != "unknown" {
		t.Fatalf("recovered: %+v", op)
	}

	// The slot switched away from gets its answer and writes it.
	result := json.RawMessage(`{"status":200,"body":"eyJvayI6dHJ1ZX0="}`)
	if err := d.FinishClientOp(ctx, late, "done", result); err != nil {
		t.Fatal(err)
	}
	if op := state(late); op.State != "done" || len(op.Result) == 0 {
		t.Fatalf("finished after recovery: %+v", op)
	}
	// Once finished, a second outcome is not written over it.
	if err := d.FinishClientOp(ctx, late, "failed", json.RawMessage(`{"status":409,"body":""}`)); err != nil {
		t.Fatal(err)
	}
	if op := state(late); op.State != "done" {
		t.Fatalf("finished twice: %+v", op)
	}

	// An answer that keeps no receipt lets the recovered one go, so the same op id runs again.
	if err := d.ForgetClientOp(ctx, forgotten); err != nil {
		t.Fatal(err)
	}
	if op := state(forgotten); op != nil {
		t.Fatalf("forgotten after recovery: %+v", op)
	}

	// A receipt its executor made unknown, with a result, is not the start's to hand back.
	if err := d.FinishClientOp(ctx, final, "done", result); err != nil {
		t.Fatal(err)
	}
	if err := d.ForgetClientOp(ctx, final); err != nil {
		t.Fatal(err)
	}
	if op := state(final); op == nil || op.State != "unknown" {
		t.Fatalf("an executor's own unknown changed: %+v", op)
	}
}
