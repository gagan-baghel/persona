package managedworkspace

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

// A re-dispatch can adopt a failed receipt only after cancelling its owner.
// An equivalent intent retries the same receipt and a held lease pins it.
func TestPrepareFailedWorkspaceRedispatch(t *testing.T) {
	for _, name := range []string{"changed input", "same input", "workspace in use"} {
		t.Run(name, func(t *testing.T) {
			const first, second = "op_first", "op_second"
			ctx := t.Context()
			var receipt taskworkspace.Record
			var cancelled []string
			var lastPrepare taskworkspace.Request
			c, store := workspaceFixture(t, func(_ context.Context, _, method string, params any) (any, error) {
				req := params.(taskworkspace.Request)
				switch method {
				case taskworkspace.MethodPrefix + "inspect":
					if receipt.OperationID != req.OperationID {
						return taskworkspace.Record{WorkspaceID: req.WorkspaceID, OperationID: req.OperationID, NodeOperationID: receipt.OperationID,
							Error: taskworkspace.Failure("operation_conflict", "inspect", req.OperationID, "", "")}, nil
					}
				case taskworkspace.MethodPrefix + "prepare":
					if receipt.OperationID != "" && receipt.OperationID != req.OperationID &&
						(receipt.OperationID != req.PreviousOperationID || receipt.State != "cancelled") {
						t.Fatalf("prepare reached a Node whose receipt was still held: %+v", receipt)
					}
					lastPrepare = req
					receipt = readyReceipt(req)
					if req.OperationID == first {
						receipt.State = "failed"
						receipt.Error = taskworkspace.Failure("git_layout_mismatch", "worktree", first, "web", "")
					}
				case taskworkspace.MethodPrefix + "cancel":
					if receipt.OperationID != req.OperationID {
						t.Fatalf("cancelled the wrong receipt: %+v", req)
					}
					receipt.State, receipt.Error = "cancelled", nil
					cancelled = append(cancelled, req.OperationID)
				default:
					t.Fatalf("unexpected Node call %s", method)
				}
				return receipt, nil
			})
			in := NamingRequest{operationID: first, machineID: "box", layout: repositorywire.LayoutRoot, selectedRepoIDs: []string{"web"}}
			failed, err := c.PrepareIntent(ctx, testTodoID, in)
			if err != nil || failed.State != "failed" || failed.Error == nil || failed.Error.Code != "git_layout_mismatch" {
				t.Fatalf("first prepare = %+v, %v; want failed", failed, err)
			}
			if name != "same input" {
				if _, err := store.SetTodoWorkspaceRules(ctx, testTodoID, 0, json.RawMessage(`{"branch_template":"chore/{task-id}"}`)); err != nil {
					t.Fatal(err)
				}
			}
			if name == "workspace in use" {
				// A failed result can retain an earlier launch lease.
				result := *failed
				result.State, result.Error, result.Repositories = "ready", nil, readyReceipt(lastPrepare).Repositories
				ready, err := store.SaveTaskWorkspaceResult(ctx, testTodoID, first, failed.Revision, result)
				if err != nil {
					t.Fatal(err)
				}
				busy, err := store.MutateTaskWorkspace(ctx, testTodoID, first, ready.Revision, "acquire", "launch_example")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := store.SaveTaskWorkspaceResult(ctx, testTodoID, first, busy.Revision, *failed); err != nil {
					t.Fatal(err)
				}
			}
			in.operationID = second
			result, err := c.PrepareIntent(ctx, testTodoID, in)
			switch name {
			case "changed input":
				if err != nil || result.State != "ready" || result.Error != nil || result.WorkspaceID != failed.WorkspaceID || lastPrepare.PreviousOperationID != first {
					t.Fatalf("re-dispatch = %+v, %v; want adoption of %s", result, err, first)
				}
				old, err := store.TaskWorkspace(ctx, testTodoID, first)
				if err != nil || old.State != "cancelled" || len(cancelled) != 1 || cancelled[0] != first {
					t.Fatalf("failed operation = %+v, %v, cancellations %v; want cancelled", old, err, cancelled)
				}
			case "same input":
				if err != nil || result.OperationID != first || len(cancelled) != 0 {
					t.Fatalf("re-dispatch = %+v, %v, cancellations %v; want retry of %s", result, err, cancelled, first)
				}
			case "workspace in use":
				p, ok := err.(*taskworkspace.Problem)
				if !ok || p.Code != "operation_conflict" || len(cancelled) != 0 {
					t.Fatalf("re-dispatch error = %v, cancellations %v; want conflict", err, cancelled)
				}
			}
		})
	}
}
