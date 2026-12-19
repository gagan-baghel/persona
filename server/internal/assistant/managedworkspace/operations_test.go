package managedworkspace

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

func TestBackendWorkspaceCallAllowsColdFetchAndPreservesTimeoutCode(t *testing.T) {
	base := platformtest.NewBase(t)
	c := New(workspaceTestHost{FakeBase: base})
	req := taskworkspace.Request{WorkspaceID: "ws_timeout", OperationID: "op_timeout"}
	req.Plan.Source.MachineID = "server"
	req.Plan.Source.Repositories.Repositories = []repositorywire.PreparationRepository{{RepoID: "first"}, {RepoID: "second"}}
	base.HandleCalls(func(ctx context.Context, _ string, method string, _ any) (any, error) {
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Errorf("%s has no deadline", method)
		}
		left := time.Until(deadline)
		switch method {
		case taskworkspace.MethodPrefix + "prepare":
			if left <= 20*time.Minute {
				t.Errorf("prepare budget %v cannot cover two sequential cold fetches", left)
			}
			return taskworkspace.Record{
				WorkspaceID: req.WorkspaceID, OperationID: req.OperationID, State: "failed",
				Error: taskworkspace.Failure("source_fetch_timeout", "source", req.OperationID, "second", ""),
			}, nil
		case taskworkspace.MethodPrefix + "inspect":
			if left > 5*time.Minute {
				t.Errorf("inspect budget increased to %v", left)
			}
			return taskworkspace.Record{WorkspaceID: req.WorkspaceID}, nil
		}
		t.Fatalf("unexpected method %s", method)
		return nil, nil
	})
	got, err := c.call(t.Context(), "prepare", req)
	if err != nil || got.Error == nil || got.Error.Code != "source_fetch_timeout" || !slices.Contains(got.Error.Actions, "retry") {
		t.Fatalf("prepare = %+v, %v; want retryable fetch timeout", got, err)
	}
	if _, err := c.call(t.Context(), "inspect", req); err != nil {
		t.Fatal(err)
	}
}

// A failed node RPC at the workspace call boundary must surface as operation_unknown carrying the RPC cause in Reason,
// not a reason-less code that cannot distinguish a timeout from a closed connection (#21297). Reverting the
// FailureReason(..., err) line makes Reason empty and this test fails.
func TestBackendWorkspaceCallUnknownCarriesReason(t *testing.T) {
	base := platformtest.NewBase(t)
	c := New(workspaceTestHost{FakeBase: base})
	wantCause := "rpc: connection closed while session.start was in flight"
	base.HandleCalls(func(context.Context, string, string, any) (any, error) {
		return nil, errors.New(wantCause)
	})

	req := taskworkspace.Request{WorkspaceID: "ws_reason", OperationID: "op_reason"}
	req.Plan.RootPath = "/example/ws"
	req.Plan.Source.MachineID = "server"
	_, err := c.call(t.Context(), "acquire", req)
	var p *taskworkspace.Problem
	if !errors.As(err, &p) {
		t.Fatalf("want *taskworkspace.Problem, got %T %v", err, err)
	}
	if p.Code != "operation_unknown" {
		t.Fatalf("code = %q", p.Code)
	}
	if !strings.Contains(p.Reason, wantCause) {
		t.Fatalf("operation_unknown lost the underlying cause: reason=%q", p.Reason)
	}
	if !strings.Contains(p.Error(), wantCause) {
		t.Fatalf("Error() should include the cause, got %q", p.Error())
	}
}
