package managedworkspace

import (
	"context"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

// Replacement keeps the previous revision that the store must still see when
// adopting a corrected plan.
type Replacement struct {
	plan        *workspacenaming.Plan
	operationID string
	previous    *taskworkspace.Record
}

func (r *Replacement) NamingPlan() (*workspacenaming.Plan, string) { return r.plan, r.operationID }

func (c Component) PrepareReplacement(ctx context.Context, r *Replacement) (*taskworkspace.Record, error) {
	return c.Prepare(ctx, r.plan.Source.TodoID, r.operationID, r.previous)
}

// PrepareAcrossHosts keeps the original checkout and its physical receipt
// on the source node. The old revision fences manager-side admission while
// the node checks the checkout and the target reserves its own operation.
func (c Component) PrepareAcrossHosts(ctx context.Context, id, op string, old *taskworkspace.Record) (*taskworkspace.Record, error) {
	if old.Plan.Source.Manager != c.host.ManagerIdentity() || old.Cleanup != nil {
		return nil, taskworkspace.Failure("operation_conflict", "prepare", old.OperationID, "", old.Plan.RootPath)
	}
	observed, err := c.inspectCrossHostWorkspace(ctx, old)
	if err != nil {
		return nil, err
	}
	if len(old.Uses) != 0 {
		if err := c.ReleaseStoppedUses(ctx, old, "", true); err != nil {
			return nil, err
		}
		old, err = c.TaskWorkspace(ctx, id, old.OperationID)
		if err != nil {
			return nil, err
		}
		if old == nil {
			return nil, taskworkspace.Failure("not_found", "prepare", op, "", "")
		}
		// Capture the manager revision before resampling the node. A new claim
		// during inspection must make BeginTaskWorkspace reject the replacement.
		observed, err = c.inspectCrossHostWorkspace(ctx, old)
		if err != nil {
			return nil, err
		}
	}
	if len(old.Uses) != 0 || len(observed.Uses) != 0 || observed.Launch != nil {
		reason := fmt.Errorf("workspace %s on %s still has an active use or session", old.Plan.RootPath, old.Plan.Source.MachineID)
		if observed.Launch != nil && observed.Launch.SessionID != "" {
			reason = fmt.Errorf("workspace %s on %s is still held by agent %s", old.Plan.RootPath, old.Plan.Source.MachineID, observed.Launch.SessionID)
		} else if len(old.Uses) > 0 {
			reason = fmt.Errorf("workspace %s on %s still has active use(s) %s", old.Plan.RootPath, old.Plan.Source.MachineID, strings.Join(old.Uses, ", "))
		}
		return nil, taskworkspace.FailureReason("worktree_in_use", "prepare", old.OperationID, "", old.Plan.RootPath, reason)
	}
	return c.Prepare(ctx, id, op, old)
}

// PlanReplacement preserves the old checkout. The Node must attest drift,
// or a clean continuation, and release every old launch before replacement.
// A timeout, lost reply or different Node never authorizes replacement.
func (c Component) PlanReplacement(ctx context.Context, id, machine, op, dispatchOp string, old *taskworkspace.Record, continuing bool) (*Replacement, error) {
	if old.Plan.Source.MachineID != machine || old.Plan.Source.Manager != c.host.ManagerIdentity() {
		return nil, nil
	}
	view, err := c.Inspect(ctx, id, old.OperationID)
	if err != nil {
		return nil, err
	}
	observed := view.observation
	if observed == nil || observed.OperationID != old.OperationID || observed.NodeOperationID != old.OperationID ||
		observed.WorkspaceID != old.WorkspaceID || observed.InputDigest != old.InputDigest {
		return nil, nil
	}
	drifted := observed.Error != nil && observed.Error.Code == "workspace_drift"
	cleanContinuation := continuing && old.OperationID != op &&
		taskworkspace.CanReplaceCleanContinuation(old, observed)
	if !drifted && !cleanContinuation {
		return nil, nil
	}
	if err := c.ReleaseStoppedUses(ctx, old, "", true); err != nil {
		return nil, err
	}
	old, err = c.TaskWorkspace(ctx, id, old.OperationID)
	if err != nil {
		return nil, err
	}
	if old == nil {
		return nil, taskworkspace.Failure("not_found", "prepare", op, "", "")
	}
	naming := c.host.Store().(PlanStore)
	suffix := "-retry-" + taskworkspace.Hash([]string{dispatchOp, old.OperationID})[:10]
	replacement := "op_" + taskworkspace.Hash(suffix)[:24]
	plan, err := naming.WorkspaceNamingPlan(ctx, id, replacement)
	if err != nil {
		return nil, err
	}
	if plan == nil {
		requested, err := naming.WorkspaceNamingPlan(ctx, id, op)
		if err != nil {
			return nil, err
		}
		if requested == nil {
			return nil, taskworkspace.Failure("not_found", "plan", op, "", "")
		}
		source := requested.Source
		source.Rules.TaskDirectoryTemplate += suffix
		if source.TaskBranch == "" && len(source.Repositories.Repositories) > 0 {
			source.Rules.BranchTemplate += suffix
		}
		var preview workspacenaming.Preview
		if err := c.host.Call(ctx, machine, "workspace.naming.resolve", source, &preview); err != nil {
			return nil, err
		}
		if preview.Plan == nil {
			return nil, taskworkspace.Failure("naming_incomplete", "plan", replacement, "", "")
		}
		if err := validateWorkspaceNamingPlan(*preview.Plan, source); err != nil {
			return nil, err
		}
		rules, err := naming.TodoWorkspaceRules(ctx, id)
		if err != nil {
			return nil, err
		}
		plan, err = naming.SaveWorkspaceNamingPlan(ctx, id, replacement, rules.Revision, *preview.Plan)
		if err != nil {
			return nil, err
		}
	}
	return &Replacement{plan: plan, operationID: replacement, previous: old}, nil
}
