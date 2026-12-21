package db

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// The state column's text and AssistantStartOpState convert both ways for every state the CHECK constraint allows,
// and any other text is no state.
func TestAssistantStartOpStateColumnText(t *testing.T) {
	for raw, want := range map[string]AssistantStartOpState{
		"pending": AssistantStartOpPending, "done": AssistantStartOpDone, "failed": AssistantStartOpFailed, "unknown": AssistantStartOpUnknown,
	} {
		got, ok := ParseAssistantStartOpState(raw)
		if !ok || got != want || !got.Valid() || got.String() != raw {
			t.Errorf("%q: parsed %v (%v), valid %v, written back %q", raw, got, ok, got.Valid(), got.String())
		}
	}
	for _, raw := range []string{"", "PENDING", " done", "started", "unknown\n"} {
		if got, ok := ParseAssistantStartOpState(raw); ok || got.Valid() || got != (AssistantStartOpState{}) {
			t.Errorf("%q read as state %q", raw, got.String())
		}
	}
	if (AssistantStartOpState{}).Valid() || (AssistantStartOpState{}).String() != "" {
		t.Error("the zero state is valid")
	}
}

func TestAssistantStartOpsLifecycleAndLateFinishAfterRecovery(t *testing.T) {
	if !slices.Contains(ManagerTables(), "assistant_start_ops") || slices.Contains(HubTables(), "assistant_start_ops") {
		t.Fatalf("assistant_start_ops must belong to ManagerTables only: manager=%v hub=%v",
			slices.Contains(ManagerTables(), "assistant_start_ops"), slices.Contains(HubTables(), "assistant_start_ops"))
	}
	ctx := t.Context()
	d, err := Open(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	begin := func(id proto.StartOpID, caller string) {
		t.Helper()
		op, claimed, err := d.BeginAssistantStartOp(ctx, AssistantStartOp{
			OpID: id, Caller: caller, Digest: "digest-" + id.String(),
		})
		if err != nil || !claimed || op == nil || op.State != AssistantStartOpPending || op.Caller != caller {
			t.Fatalf("claim (%s,%s): op=%+v claimed=%v err=%v", id, caller, op, claimed, err)
		}
	}
	read := func(id proto.StartOpID) *AssistantStartOp {
		t.Helper()
		op, err := d.AssistantStartOp(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return op
	}

	const sharedID proto.StartOpID = "00000000-0000-4000-8000-000000023538"
	begin(sharedID, "ext:lark")
	if stored, claimed, err := d.BeginAssistantStartOp(ctx, AssistantStartOp{
		OpID: sharedID, Caller: "ext:other", Digest: "other",
	}); err != nil || claimed || stored == nil || stored.Caller != "ext:lark" || stored.Digest != "digest-"+sharedID.String() {
		t.Fatalf("duplicate claim = (%+v, %v, %v)", stored, claimed, err)
	}

	const (
		late      proto.StartOpID = "00000000-0000-4000-8000-000000023539"
		forgotten proto.StartOpID = "00000000-0000-4000-8000-000000023540"
		final     proto.StartOpID = "00000000-0000-4000-8000-000000023541"
	)
	for _, id := range []proto.StartOpID{late, forgotten, final} {
		begin(id, "dev:phone")
	}
	if ok, err := d.BindAssistantStartTarget(ctx, final, "m1"); err != nil || !ok {
		t.Fatalf("bind target = %v, %v", ok, err)
	}
	if err := d.FinishAssistantStartOp(ctx, final, AssistantStartOpUnknown, []byte(`{"status":502,"body":{"code":"send_in_doubt"}}`)); err != nil {
		t.Fatal(err)
	}
	if err := d.RecoverAssistantStartOps(ctx); err != nil {
		t.Fatal(err)
	}
	if op := read(late); op == nil || op.State != AssistantStartOpUnknown || op.RecoveredAt.IsZero() {
		t.Fatalf("recovered late op = %+v", op)
	}

	result := []byte(`{"status":200,"body":{"session":{"machine_id":"m1","session_id":"s1"}}}`)
	if err := d.FinishAssistantStartOp(ctx, late, AssistantStartOpDone, result); err != nil {
		t.Fatal(err)
	}
	if op := read(late); op == nil || op.State != AssistantStartOpDone || len(op.Result) == 0 || !op.RecoveredAt.IsZero() {
		t.Fatalf("late finished op = %+v", op)
	}
	// Once finalized, a second write must not overwrite it.
	if err := d.FinishAssistantStartOp(ctx, late, AssistantStartOpFailed, []byte(`{"status":409}`)); err != nil {
		t.Fatal(err)
	}
	if op := read(late); op == nil || op.State != AssistantStartOpDone {
		t.Fatalf("finished op overwritten: %+v", op)
	}

	// ForgetAssistantStartOp drops a recovered receipt so a retry can claim it.
	if err := d.ForgetAssistantStartOp(ctx, forgotten); err != nil {
		t.Fatal(err)
	}
	if op := read(forgotten); op != nil {
		t.Fatalf("forgotten op survived: %+v", op)
	}

	// An executor-written unknown with a result is never overwritten by Finish or Forget,
	// but can be upgraded to done by ReconcileAssistantStartOp when the node confirms the session started.
	if err := d.FinishAssistantStartOp(ctx, final, AssistantStartOpDone, result); err != nil {
		t.Fatal(err)
	}
	if err := d.ForgetAssistantStartOp(ctx, final); err != nil {
		t.Fatal(err)
	}
	if op := read(final); op == nil || op.State != AssistantStartOpUnknown {
		t.Fatalf("executor unknown changed: %+v", op)
	}
	if err := d.ReconcileAssistantStartOp(ctx, final, "m2", result); err != nil {
		t.Fatal(err)
	}
	if op := read(final); op.State != AssistantStartOpUnknown || op.TargetMachineID != "m1" {
		t.Fatalf("wrong computer settled receipt: %+v", op)
	}
	if err := d.ReconcileAssistantStartOp(ctx, final, "m1", result); err != nil {
		t.Fatal(err)
	}
	if op := read(final); op == nil || op.State != AssistantStartOpDone || string(op.Result) == "" {
		t.Fatalf("reconciled unknown = %+v", op)
	}

	// Expiry deletion and cleanup remove expired terminal rows while preserving live pending rows.
	const livePending proto.StartOpID = "00000000-0000-4000-8000-000000023542"
	begin(livePending, "ext:lark")
	if _, err := d.pool.Exec(ctx, `UPDATE assistant_start_ops SET created_at = now() - interval '31 days' WHERE op_id IN ($1, $2)`,
		late.String(), livePending.String()); err != nil {
		t.Fatal(err)
	}
	if deleted, err := d.DeleteExpiredAssistantStartOp(ctx, livePending, time.Now().Add(-30*24*time.Hour)); err != nil || deleted {
		t.Fatalf("DeleteExpiredAssistantStartOp touched pending row: deleted=%v err=%v", deleted, err)
	}
	if deleted, err := d.DeleteExpiredAssistantStartOp(ctx, late, time.Now().Add(-30*24*time.Hour)); err != nil || !deleted {
		t.Fatalf("DeleteExpiredAssistantStartOp expired row: deleted=%v err=%v", deleted, err)
	}
	if op := read(late); op != nil {
		t.Fatalf("expired op still present: %+v", op)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE assistant_start_ops SET created_at = now() - interval '31 days' WHERE op_id = $1`, final.String()); err != nil {
		t.Fatal(err)
	}
	if err := d.CleanupAssistantStartOps(ctx, time.Now().Add(-30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if op := read(final); op != nil {
		t.Fatalf("CleanupAssistantStartOps kept expired row: %+v", op)
	}
	if op := read(livePending); op == nil || op.State != AssistantStartOpPending {
		t.Fatalf("CleanupAssistantStartOps dropped pending row: %+v", op)
	}
}

func TestAssistantStartOpsStorageChecks(t *testing.T) {
	ctx := t.Context()
	d, err := Open(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	_, err = d.pool.Exec(ctx, `INSERT INTO assistant_start_ops (op_id, caller, digest, state)
		VALUES ('bad-state', '', 'd', 'bogus')`)
	requireStorageCheckViolation(t, err, "assistant_start_ops_state_check")

	for _, invalid := range []string{`[]`, `null`, `false`, `"text"`} {
		_, err = d.pool.Exec(ctx, `INSERT INTO assistant_start_ops (op_id, caller, digest, state, result)
			VALUES ('bad-result', '', 'd', 'done', $1)`, json.RawMessage(invalid))
		requireStorageCheckViolation(t, err, "assistant_start_ops_result_check")
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO assistant_start_ops (op_id, caller, digest, state, result)
		VALUES ('good-result', '', 'd', 'done', $1)`, json.RawMessage(`{"status":200,"body":{"session":{"session_id":"s1"}}}`)); err != nil {
		t.Fatalf("valid object result rejected: %v", err)
	}
}

func TestPendingAssistantStartOpsIndexed(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	if _, err := d.pool.Exec(ctx, `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := d.pool.Query(ctx, `EXPLAIN `+recoverAssistantStartOpsSQL)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if plan := strings.Join(lines, "\n"); !strings.Contains(plan, "assistant_start_ops_pending_idx") {
		t.Fatalf("RecoverAssistantStartOps does not use assistant_start_ops_pending_idx:\n%s", plan)
	}
}

// Only one successful bind authorizes a send, even when two workers picked the same target.
func TestAssistantStartTargetSingleAssignment(t *testing.T) {
	ctx := t.Context()
	d, err := Open(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	claim := func(id proto.StartOpID) {
		t.Helper()
		row, claimed, err := d.BeginAssistantStartOp(ctx, AssistantStartOp{OpID: id, Caller: "phone", Digest: "digest"})
		if err != nil || !claimed || row == nil || row.TargetMachineID != "" {
			t.Fatalf("claim = %+v, %v, %v", row, claimed, err)
		}
	}
	bind := func(id proto.StartOpID, target wireids.MachineID, want bool) {
		t.Helper()
		if ok, err := d.BindAssistantStartTarget(ctx, id, target); err != nil || ok != want {
			t.Fatalf("bind %s to %q = %v, %v, want %v", id, target, ok, err, want)
		}
	}
	bind("missing", "first", false)
	claim("bound")
	bind("bound", "", false)
	bind("bound", "first", true)
	bind("bound", "first", false)
	bind("bound", "second", false)
	claim("legacy")
	claim("finished")
	if err := d.FinishAssistantStartOp(ctx, "finished", AssistantStartOpFailed, nil); err != nil {
		t.Fatal(err)
	}
	bind("finished", "first", false)
	if err := d.RecoverAssistantStartOps(ctx); err != nil {
		t.Fatal(err)
	}
	bind("legacy", "second", false)
	if err := d.ReconcileAssistantStartOp(ctx, "legacy", "second", []byte(`{"status":200}`)); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[proto.StartOpID]wireids.MachineID{"bound": "first", "legacy": ""} {
		row, err := d.AssistantStartOp(ctx, id)
		if err != nil || row == nil || row.State != AssistantStartOpUnknown || row.TargetMachineID != want {
			t.Fatalf("recovered %s = %+v, %v", id, row, err)
		}
	}
}
