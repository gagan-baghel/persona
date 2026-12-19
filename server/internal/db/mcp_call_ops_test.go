package db

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMCPCallOpsLifecycleAndLateFinishAfterRecovery(t *testing.T) {
	if !slices.Contains(ManagerTables(), "mcp_call_ops") || slices.Contains(HubTables(), "mcp_call_ops") {
		t.Fatalf("mcp_call_ops must belong to ManagerTables only: manager=%v hub=%v",
			slices.Contains(ManagerTables(), "mcp_call_ops"), slices.Contains(HubTables(), "mcp_call_ops"))
	}
	ctx := t.Context()
	d, err := Open(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	begin := func(machine, session, id string) {
		t.Helper()
		op, claimed, err := d.BeginMCPCallOp(ctx, MCPCallOp{
			MachineID: machine, SessionID: session, OpID: id, Digest: "digest-" + id,
		})
		if err != nil || !claimed || op == nil || op.State != MCPCallOpPending {
			t.Fatalf("claim (%s,%s,%s): op=%+v claimed=%v err=%v", machine, session, id, op, claimed, err)
		}
	}
	read := func(machine, session, id string) *MCPCallOp {
		t.Helper()
		op, err := d.MCPCallOp(ctx, machine, session, id)
		if err != nil {
			t.Fatal(err)
		}
		return op
	}

	// Distinct sessions with the same op_id are isolated.
	begin("node-a", "sess-1", "op-shared")
	begin("node-a", "sess-2", "op-shared")
	if stored, claimed, err := d.BeginMCPCallOp(ctx, MCPCallOp{
		MachineID: "node-a", SessionID: "sess-1", OpID: "op-shared", Digest: "other",
	}); err != nil || claimed || stored == nil || stored.Digest != "digest-op-shared" {
		t.Fatalf("duplicate claim = (%+v, %v, %v)", stored, claimed, err)
	}

	// Recovery + late finish / forget semantics (mirrors client_ops_recovered_test.go).
	const late, forgotten, final = "op-late", "op-forgotten", "op-final"
	for _, id := range []string{late, forgotten, final} {
		begin("node-a", "sess-r", id)
	}
	if err := d.FinishMCPCallOp(ctx, "node-a", "sess-r", final, MCPCallOpUnknown, json.RawMessage(`{"content":[],"is_error":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := d.RecoverMCPCallOps(ctx); err != nil {
		t.Fatal(err)
	}
	if op := read("node-a", "sess-r", late); op == nil || op.State != MCPCallOpUnknown || op.RecoveredAt == nil {
		t.Fatalf("recovered late op = %+v", op)
	}

	result := json.RawMessage(`{"content":[{"type":"text","text":"ok"}],"is_error":false}`)
	if err := d.FinishMCPCallOp(ctx, "node-a", "sess-r", late, MCPCallOpDone, result); err != nil {
		t.Fatal(err)
	}
	if op := read("node-a", "sess-r", late); op == nil || op.State != MCPCallOpDone || len(op.Result) == 0 || op.RecoveredAt != nil {
		t.Fatalf("late finished op = %+v", op)
	}
	// Once finalized, a second write must not overwrite it.
	if err := d.FinishMCPCallOp(ctx, "node-a", "sess-r", late, MCPCallOpFailed, json.RawMessage(`{"content":[],"is_error":true}`)); err != nil {
		t.Fatal(err)
	}
	if op := read("node-a", "sess-r", late); op == nil || op.State != MCPCallOpDone {
		t.Fatalf("finished op overwritten: %+v", op)
	}

	// ForgetMCPCallOp drops a recovered receipt so a retry can claim it.
	if err := d.ForgetMCPCallOp(ctx, "node-a", "sess-r", forgotten); err != nil {
		t.Fatal(err)
	}
	if op := read("node-a", "sess-r", forgotten); op != nil {
		t.Fatalf("forgotten op survived: %+v", op)
	}

	// An executor-written unknown with a result is never overwritten or forgotten.
	if err := d.FinishMCPCallOp(ctx, "node-a", "sess-r", final, MCPCallOpDone, result); err != nil {
		t.Fatal(err)
	}
	if err := d.ForgetMCPCallOp(ctx, "node-a", "sess-r", final); err != nil {
		t.Fatal(err)
	}
	if op := read("node-a", "sess-r", final); op == nil || op.State != MCPCallOpUnknown {
		t.Fatalf("executor unknown changed: %+v", op)
	}

	// Expiry deletion & cleanup remove expired terminal rows while preserving live pending rows.
	begin("node-a", "sess-ttl", "op-live-pending")
	if _, err := d.pool.Exec(ctx, `UPDATE mcp_call_ops SET created_at = now() - interval '2 days' WHERE op_id IN ($1, $2)`,
		late, "op-live-pending"); err != nil {
		t.Fatal(err)
	}
	if deleted, err := d.DeleteExpiredMCPCallOp(ctx, "node-a", "sess-ttl", "op-live-pending", time.Now().Add(-time.Hour)); err != nil || deleted {
		t.Fatalf("DeleteExpiredMCPCallOp touched pending row: deleted=%v err=%v", deleted, err)
	}
	if deleted, err := d.DeleteExpiredMCPCallOp(ctx, "node-a", "sess-r", late, time.Now().Add(-time.Hour)); err != nil || !deleted {
		t.Fatalf("DeleteExpiredMCPCallOp expired row: deleted=%v err=%v", deleted, err)
	}
	if op := read("node-a", "sess-r", late); op != nil {
		t.Fatalf("expired op still present: %+v", op)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE mcp_call_ops SET created_at = now() - interval '2 days' WHERE op_id = $1`, final); err != nil {
		t.Fatal(err)
	}
	if err := d.CleanupMCPCallOps(ctx, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if op := read("node-a", "sess-r", final); op != nil {
		t.Fatalf("CleanupMCPCallOps kept expired row: %+v", op)
	}
	if op := read("node-a", "sess-ttl", "op-live-pending"); op == nil || op.State != MCPCallOpPending {
		t.Fatalf("CleanupMCPCallOps dropped pending row: %+v", op)
	}
}

func TestMCPCallOpsStorageChecks(t *testing.T) {
	ctx := t.Context()
	d, err := Open(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	_, err = d.pool.Exec(ctx, `INSERT INTO mcp_call_ops (machine_id, session_id, op_id, digest, state)
		VALUES ('m', 's', 'bad-state', 'd', 'bogus')`)
	requireStorageCheckViolation(t, err, "mcp_call_ops_state_check")

	for _, invalid := range []string{`[]`, `null`, `false`, `"text"`} {
		_, err = d.pool.Exec(ctx, `INSERT INTO mcp_call_ops (machine_id, session_id, op_id, digest, state, result)
			VALUES ('m', 's', 'bad-result', 'd', 'done', $1)`, json.RawMessage(invalid))
		requireStorageCheckViolation(t, err, "mcp_call_ops_result_check")
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO mcp_call_ops (machine_id, session_id, op_id, digest, state, result)
		VALUES ('m', 's', 'good-result', 'd', 'done', $1)`, json.RawMessage(`{"content":[],"is_error":false}`)); err != nil {
		t.Fatalf("valid object result rejected: %v", err)
	}
}

func TestPendingMCPCallOpsIndexed(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	if _, err := d.pool.Exec(ctx, `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := d.pool.Query(ctx, `EXPLAIN `+recoverMCPCallOpsSQL)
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
	if plan := strings.Join(lines, "\n"); !strings.Contains(plan, "mcp_call_ops_pending_idx") {
		t.Fatalf("RecoverMCPCallOps does not use mcp_call_ops_pending_idx:\n%s", plan)
	}
}
