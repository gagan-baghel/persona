package managedworkspace

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

func TestFreezeNamingPlanReusesSelectionAcrossEntrypoints(t *testing.T) {
	c, store := workspaceFixture(t, nil)
	ctx := t.Context()
	in := NamingRequest{operationID: "op_named", machineID: "box", layout: repositorywire.LayoutContainer, selectedRepoIDs: []string{"web", "api"}}
	saved, err := c.SaveNamingPlan(ctx, testTodoID, in)
	if err != nil || saved.Plan == nil {
		t.Fatalf("save naming plan = %+v, %v", saved, err)
	}
	c.host.(workspaceTestHost).HandleCalls(func(context.Context, string, string, any) (any, error) {
		return nil, errors.New("the Node is offline")
	})
	retry := NamingRequest{operationID: in.operationID}
	if err := c.EnsurePlan(ctx, testTodoID, retry); err != nil {
		t.Fatalf("preparation retry could not use the frozen plan: %v", err)
	}
	if _, err := c.SaveNamingPlan(ctx, testTodoID, retry); err != repositorywire.Problem("invalid") {
		t.Fatalf("explicit save without a selection = %v; want invalid", err)
	}
	in.selectedRepoIDs = []string{"api", "web"}
	again, err := c.SaveNamingPlan(ctx, testTodoID, in)
	if err != nil || again.Plan == nil || again.Plan.Digest != saved.Plan.Digest {
		t.Fatalf("reordered selection = %+v, %v; want the same plan", again, err)
	}
	in.selectedRepoIDs = []string{}
	if _, err := c.SaveNamingPlan(ctx, testTodoID, in); err != repositorywire.Problem("revision_conflict") {
		t.Fatalf("explicit save with a changed selection = %v; want revision_conflict", err)
	}
	retry.selectedRepoIDs = []string{}
	if p, ok := errors.AsType[*taskworkspace.Problem](c.EnsurePlan(ctx, testTodoID, retry)); !ok || p.Code != "operation_conflict" {
		t.Fatalf("preparation with a changed selection = %v; want operation_conflict", p)
	}
	persisted, err := store.WorkspaceNamingPlan(ctx, testTodoID, in.operationID)
	if err != nil || persisted == nil || persisted.Digest != saved.Plan.Digest {
		t.Fatalf("frozen plan changed: %+v, %v", persisted, err)
	}
}
