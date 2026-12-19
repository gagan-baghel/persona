package managedworkspace

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

// OperationStore is the Manager's existing workspace ledger.
type OperationStore interface {
	TaskWorkspace(context.Context, string, string) (*taskworkspace.Record, error)
	BeginTaskWorkspace(context.Context, string, string, string, ...*taskworkspace.Record) (*taskworkspace.Record, error)
	MutateTaskWorkspace(context.Context, string, string, int64, string, string) (*taskworkspace.Record, error)
	SaveTaskWorkspaceResult(context.Context, string, string, int64, taskworkspace.Record) (*taskworkspace.Record, error)
}

type Inspection struct {
	workspace   *taskworkspace.Record
	observation *taskworkspace.Record
	problem     *taskworkspace.Problem
}

func (i Inspection) Observation() *taskworkspace.Record { return i.observation }

func (i Inspection) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Workspace   *taskworkspace.Record  `json:"workspace"`
		Observation *taskworkspace.Record  `json:"observation,omitempty"`
		Error       *taskworkspace.Problem `json:"error,omitempty"`
	}{Workspace: i.workspace, Observation: i.observation, Error: i.problem})
}

// TaskWorkspace reads a stored operation, or the current head when op is empty.
func (c Component) TaskWorkspace(ctx context.Context, id, op string) (*taskworkspace.Record, error) {
	st, err := c.operationStore()
	if err != nil {
		return nil, err
	}
	return st.TaskWorkspace(ctx, id, op)
}

func (c Component) operationStore() (OperationStore, error) {
	st, ok := c.host.Store().(OperationStore)
	if !ok {
		return nil, taskworkspace.Failure("store_unavailable", "manager", "", "", "")
	}
	return st, nil
}
func (c Component) readOperation(ctx context.Context, id, op string) (OperationStore, *taskworkspace.Record, error) {
	st, err := c.operationStore()
	if err != nil {
		return nil, nil, err
	}
	r, err := st.TaskWorkspace(ctx, id, op)
	if err != nil {
		return st, nil, err
	}
	if r == nil {
		return st, nil, taskworkspace.Failure("not_found", "manager", op, "", "")
	}
	if r.Plan.Source.Manager != c.host.ManagerIdentity() {
		return st, nil, taskworkspace.Failure("identity_mismatch", "manager", op, "", "")
	}
	return st, r, nil
}
func (c Component) call(ctx context.Context, method string, req taskworkspace.Request) (taskworkspace.Record, error) {
	var result taskworkspace.Record
	timeout := taskworkspace.RPCTimeout
	if method == "prepare" {
		timeout = req.PrepareTimeout()
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := c.host.Call(callCtx, req.Plan.Source.MachineID, taskworkspace.MethodPrefix+method, req, &result)
	if err != nil {
		// Keep the underlying RPC cause (deadline, closed connection, node rejection…) instead of collapsing every
		// indeterminate outcome to a reason-less operation_unknown (#21297).
		return result, taskworkspace.FailureReason("operation_unknown", method, req.OperationID, "", req.Plan.RootPath, err)
	}
	if result.Error != nil && result.WorkspaceID == "" {
		return result, result.Error
	}
	return result, nil
}

func (c Component) Capabilities(ctx context.Context, machine, op, cwd string) (taskworkspace.Capabilities, error) {
	var support taskworkspace.Capabilities
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	err := c.host.Call(ctx, machine, taskworkspace.MethodPrefix+"capabilities", nil, &support)
	if err == nil {
		return support, nil
	}
	code := "node_unavailable"
	if strings.Contains(err.Error(), "unknown method "+taskworkspace.MethodPrefix) {
		code = "unsupported"
	}
	return support, taskworkspace.Failure(code, "capability", op, "", cwd)
}

// Prepare consumes a frozen naming plan and reconciles the Node receipt.
func (c Component) Prepare(ctx context.Context, id, op string, replacing ...*taskworkspace.Record) (*taskworkspace.Record, error) {
	st, err := c.operationStore()
	if err != nil {
		return nil, err
	}
	plan, err := c.Plan(ctx, id, op)
	if err != nil {
		return nil, err
	}
	if _, ok := c.host.Device(ctx, plan.Source.MachineID); !ok {
		return nil, taskworkspace.Failure("node_unavailable", "plan", op, "", "")
	}
	support, err := c.Capabilities(ctx, plan.Source.MachineID, op, "")
	if err != nil {
		return nil, err
	}
	if support.Capability != taskworkspace.Capability || len(plan.Repositories) == 0 && !support.EmptyRepositories {
		return nil, taskworkspace.Failure("unsupported", "capability", op, "", "")
	}
	if slices.ContainsFunc(plan.Source.Repositories.Repositories, func(repo repositorywire.PreparationRepository) bool { return repo.Local != nil }) && !support.LocalGit {
		return nil, taskworkspace.Failure("unsupported", "capability", op, "", "")
	}
	current, err := st.TaskWorkspace(ctx, id, "")
	if err != nil {
		return nil, err
	}
	if len(replacing) == 0 && current != nil && current.State == "failed" && current.OperationID != op {
		retire, err := c.retireFailedBackendWorkspace(ctx, st, id, op, current, plan)
		if err != nil {
			return nil, err
		}
		if retire {
			// Record the cancellation only. BeginTaskWorkspace then names the failed operation as the new one's
			// predecessor, and the predecessor check below cancels it on the Node before the new preparation, as
			// it does after a manual cancellation. A head that never reached the Node is settled just below.
			current, err = st.MutateTaskWorkspace(ctx, id, current.OperationID, current.Revision, "cancel", "")
			if err != nil {
				return nil, err
			}
		}
	}
	if len(replacing) == 0 && current != nil && current.State == "cancelled" && current.NodeOperationID == "" {
		settled, err := c.Cancel(ctx, id, current.OperationID)
		if err != nil {
			return settled, err
		}
		if settled.Error != nil && !(settled.Error.Code == "operation_conflict" && settled.NodeOperationID != "") {
			return settled, nil
		}
	}
	r, err := st.BeginTaskWorkspace(ctx, id, op, c.host.ManagerIdentity(), replacing...)
	if err != nil {
		return nil, err
	}
	if r.State == "cancelled" || r.State == "removed" {
		return r, nil
	}
	if _, ok := c.host.Device(ctx, r.Plan.Source.MachineID); !ok {
		return r, taskworkspace.Failure("node_unavailable", "prepare", r.OperationID, "", "")
	}
	if r.PreviousOperationID != "" {
		observed, inspectErr := c.call(ctx, "inspect", r.Request())
		// A conflict echoes the requested operation and digest. Only the Node's
		// recorded owner identifies a correction it has already adopted.
		adopted := inspectErr == nil && observed.NodeOperationID == r.OperationID && observed.OperationID == r.OperationID && observed.InputDigest == r.InputDigest
		if !adopted {
			prior, err := st.TaskWorkspace(ctx, id, r.PreviousOperationID)
			if err != nil {
				return r, err
			}
			if prior == nil {
				return r, taskworkspace.Failure("operation_conflict", "prepare", op, "", "")
			}
			old, err := c.call(ctx, "cancel", prior.Request())
			if err != nil {
				return r, err
			}
			if old.Error != nil {
				return r, old.Error
			}
		}
	}
	result, err := c.host.PrepareWithMirrors(ctx, r.Request(), support.MirrorCacheOnly,
		func(ctx context.Context, req taskworkspace.Request) (taskworkspace.Record, error) {
			return c.call(ctx, "prepare", req)
		})
	if err != nil {
		result = *r
		result.Error = err.(*taskworkspace.Problem)
	}
	if result.Error != nil && result.Error.Code == "operation_busy" {
		r.Error = result.Error
		return r, nil
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return st.SaveTaskWorkspaceResult(saveCtx, id, r.OperationID, r.Revision, result)
}

// retireFailedBackendWorkspace reports whether a new operation for this to-do
// should first cancel the failed head operation. Until it is cancelled, the
// failed head refuses every operation with different input (operation_conflict),
// so a re-dispatch after any failed preparation failed again until someone
// cancelled the old operation by hand. Cancelling hands the Node's receipt to the
// new operation, which then reuses or replaces what the failed one left behind.
// A head with the same input is retried as is, and a head still in use, being
// cleaned up, or on another computer is left to the existing refusals.
func (c Component) retireFailedBackendWorkspace(ctx context.Context, st OperationStore, id, op string, current *taskworkspace.Record, plan *workspacenaming.Plan) (bool, error) {
	if len(current.Uses) > 0 || current.Cleanup != nil || current.Plan.Source.Manager != c.host.ManagerIdentity() ||
		current.Plan.Source.MachineID != plan.Source.MachineID || current.InputDigest == taskworkspace.InputKey(*plan) {
		return false, nil
	}
	// A retry of an operation that is already registered keeps its own answer.
	existing, err := st.TaskWorkspace(ctx, id, op)
	if err != nil || existing != nil {
		return false, err
	}
	return true, nil
}

// Inspect preserves the distinction between persisted business
// state and live Node observations, including an unavailable or unknown outcome.
func (c Component) Inspect(ctx context.Context, id, op string) (Inspection, error) {
	_, r, err := c.readOperation(ctx, id, op)
	if err != nil {
		return Inspection{}, err
	}
	view := Inspection{workspace: r}
	result, err := c.call(ctx, "inspect", r.Request())
	if err != nil {
		view.problem = err.(*taskworkspace.Problem)
		return view, nil
	}
	view.observation = &result
	return view, nil
}
func (c Component) Cancel(ctx context.Context, id, op string) (*taskworkspace.Record, error) {
	st, r, err := c.readOperation(ctx, id, op)
	if err != nil {
		return r, err
	}
	r, err = st.MutateTaskWorkspace(ctx, id, r.OperationID, 0, "cancel", "")
	if err != nil {
		return r, err
	}
	observation, err := c.call(ctx, "cancel", r.Request())
	if err != nil {
		r.Error = err.(*taskworkspace.Problem)
	} else {
		r.Error = observation.Error
		if observation.NodeOperationID != "" {
			r.NodeOperationID = observation.NodeOperationID
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			return st.SaveTaskWorkspaceResult(saveCtx, id, r.OperationID, r.Revision, *r)
		}
	}
	return r, nil
}
func (c Component) Cleanup(ctx context.Context, id, op string, force, deleteBranch bool) (*taskworkspace.Record, error) {
	st, r, err := c.readOperation(ctx, id, op)
	if err != nil {
		return r, err
	}
	if r.State == "removed" {
		return r, nil
	}
	if slices.ContainsFunc(r.Uses, func(use string) bool { return strings.HasPrefix(use, "launch_") }) {
		if err := c.ReleaseStoppedUses(ctx, r, "", false); err != nil {
			return r, err
		}
		_, r, err = c.readOperation(ctx, id, op)
		if err != nil {
			return r, err
		}
	}
	if r.NodeOperationID != "" && r.NodeOperationID != r.OperationID {
		owned, err := st.TaskWorkspace(ctx, id, r.NodeOperationID)
		if err != nil {
			return r, err
		}
		if owned == nil || owned.WorkspaceID != r.WorkspaceID || owned.NodeOperationID != "" && owned.NodeOperationID != owned.OperationID {
			return r, taskworkspace.Failure("identity_mismatch", "cleanup", r.OperationID, "", r.Plan.RootPath)
		}
		physical, err := c.Cleanup(ctx, id, owned.OperationID, force, deleteBranch)
		if err != nil {
			return r, err
		}
		if physical.State != "removed" {
			r.Error = physical.Error
			return r, nil
		}
		r, err = st.MutateTaskWorkspace(ctx, id, r.OperationID, r.Revision, "cleanup", "")
		if err != nil {
			return r, err
		}
		result := *r
		result.State = "removed"
		result.Cleanup = physical.Cleanup
		result.Repositories = physical.Repositories
		result.Error = nil
		return st.SaveTaskWorkspaceResult(ctx, id, r.OperationID, r.Revision, result)
	}
	r, err = st.MutateTaskWorkspace(ctx, id, r.OperationID, r.Revision, "cleanup", "")
	if err != nil {
		return r, err
	}
	req := r.Request()
	req.Force = force
	req.DeleteBranch = deleteBranch
	result, err := c.call(ctx, "cleanup", req)
	if err != nil {
		result = *r
		result.Error = err.(*taskworkspace.Problem)
	}
	if result.Error != nil && result.Error.Code == "operation_busy" {
		result = *r
		result.Error = taskworkspace.Failure("operation_unknown", "cleanup", r.OperationID, "", r.Plan.RootPath)
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return st.SaveTaskWorkspaceResult(saveCtx, id, r.OperationID, r.Revision, result)
}

// Acquire and CheckUse are T4's admission
// boundary. Keep the use until the session has stopped; unknown calls retain it.
func (c Component) Acquire(ctx context.Context, id, op, use string) (*taskworkspace.Record, error) {
	st, r, err := c.readOperation(ctx, id, op)
	if err != nil {
		return r, err
	}
	r, err = st.MutateTaskWorkspace(ctx, id, r.OperationID, r.Revision, "acquire", use)
	if err != nil {
		return r, err
	}
	req := r.Request()
	req.UseID = use
	result, err := c.call(ctx, "acquire", req)
	if err != nil {
		return r, err
	}
	if result.Error != nil {
		return r, result.Error
	}
	if result.OperationID != r.OperationID || result.WorkspaceID != r.WorkspaceID || result.InputDigest != r.InputDigest || result.State != "ready" || result.Plan.Digest != r.Plan.Digest || workspacenaming.CheckPlan(result.Plan) != nil || taskworkspace.ValidateReady(result) != nil {
		return r, taskworkspace.Failure("result_mismatch", "acquire", r.OperationID, "", r.Plan.RootPath)
	}
	return c.CheckUse(ctx, id, r.OperationID, use)
}
func (c Component) CheckUse(ctx context.Context, id, op, use string) (*taskworkspace.Record, error) {
	st, err := c.operationStore()
	if err != nil {
		return nil, err
	}
	return st.MutateTaskWorkspace(ctx, id, op, 0, "check", use)
}
func (c Component) Release(ctx context.Context, id, op, use string) (*taskworkspace.Record, error) {
	st, r, err := c.readOperation(ctx, id, op)
	if err != nil {
		return r, err
	}
	req := r.Request()
	req.UseID = use
	result, err := c.call(ctx, "release", req)
	if err != nil {
		return r, err
	}
	if result.Error != nil {
		return r, result.Error
	}
	return st.MutateTaskWorkspace(ctx, id, r.OperationID, r.Revision, "release", use)
}

// inspectIdleReceipt checks the Node's attestation of physical identity and
// occupancy. Continuation and cleanup each interpret the checkout progress.
func (c Component) inspectIdleReceipt(ctx context.Context, old *taskworkspace.Record) (taskworkspace.Record, error) {
	req := old.Request()
	req.CheckIdle = true
	observed, err := c.call(ctx, "inspect", req)
	if err != nil {
		return observed, err
	}
	if observed.Error != nil {
		return observed, observed.Error
	}
	if !observed.IdleChecked || observed.OperationID != old.OperationID || observed.NodeOperationID != old.OperationID ||
		observed.WorkspaceID != old.WorkspaceID || observed.InputDigest != old.InputDigest || observed.Plan.Digest != old.Plan.Digest ||
		(observed.State != "ready" && observed.State != "cancelled" && observed.State != "failed") {
		return observed, taskworkspace.Failure("operation_unknown", "inspect", old.OperationID, "", old.Plan.RootPath)
	}
	return observed, nil
}

func (c Component) inspectCrossHostWorkspace(ctx context.Context, old *taskworkspace.Record) (taskworkspace.Record, error) {
	observed, err := c.inspectIdleReceipt(ctx, old)
	if err != nil {
		return observed, err
	}
	if observed.Cleanup != nil {
		return observed, taskworkspace.Failure("operation_unknown", "inspect", old.OperationID, "", old.Plan.RootPath)
	}
	// Require a complete checkout even when it has already been cancelled.
	check := observed
	check.Plan = old.Plan
	check.State = "ready"
	if err := taskworkspace.ValidateReady(check); err != nil {
		return observed, err
	}
	return observed, cleanRemainingCheckouts(check)
}

func cleanRemainingCheckouts(observed taskworkspace.Record) error {
	for _, repo := range observed.Repositories {
		if repo.Removed {
			continue
		}
		if repo.Error != nil {
			return repo.Error
		}
		if repo.Dirty {
			return taskworkspace.Failure("worktree_dirty", "inspect", observed.OperationID, repo.RepoID, repo.Path)
		}
	}
	return nil
}

func (c Component) ReleaseStoppedUses(ctx context.Context, r *taskworkspace.Record, keep string, inStart bool) error {
	return taskworkspace.ReleaseStoppedUses(
		ctx, r, keep, inStart || !c.host.TaskStartOnWay(r.Plan.Source.TodoID),
		func(ctx context.Context) (*taskworkspace.Record, error) {
			view, err := c.Inspect(ctx, r.Plan.Source.TodoID, r.OperationID)
			if err != nil {
				return nil, err
			}
			return view.observation, nil
		},
		func(ctx context.Context, use string) error {
			_, err := c.Release(ctx, r.Plan.Source.TodoID, r.OperationID, use)
			return err
		},
		func(use, launchID string, err error) error {
			session := textfmt.FirstNonEmpty(launchID, use)
			return fmt.Errorf("%w: %s", err, i18n.T(c.host.Lang(ctx), "assistant-tasks_workspace.launch_owner", i18n.Args{
				"owner": r.Plan.Source.MachineID + "/" + session, "operation": r.OperationID, "path": r.Plan.RootPath,
			}))
		},
	)
}

func (c Component) PrepareIntent(ctx context.Context, id string, in NamingRequest) (*taskworkspace.Record, error) {
	if err := c.EnsurePlan(ctx, id, in); err != nil {
		return nil, err
	}
	return c.Prepare(ctx, id, in.operationID)
}

// PrepareForAdmission checks that the ready receipt belongs at the task's
// chosen placement. Use acquisition happens after the task records its launch.
func (c Component) PrepareForAdmission(ctx context.Context, id, op, machine, cwd string, requireContainer bool) (*taskworkspace.Record, error) {
	r, err := c.TaskWorkspace(ctx, id, op)
	if err != nil {
		return nil, err
	}
	if r == nil || r.State != "ready" {
		r, err = c.Prepare(ctx, id, op)
		if err != nil {
			return nil, err
		}
	}
	if r.Error != nil {
		return nil, r.Error
	}
	if r.State != "ready" || r.Plan.RootPath != cwd || r.Plan.Source.MachineID != machine {
		return nil, taskworkspace.Failure("not_ready", "admission", op, "", cwd)
	}
	if requireContainer && r.Plan.Source.Layout != repositorywire.LayoutContainer {
		return nil, taskworkspace.Failure("invalid_input", "admission", op, "", cwd)
	}
	if err := taskworkspace.ValidateReady(*r); err != nil {
		return nil, err
	}
	return r, nil
}
