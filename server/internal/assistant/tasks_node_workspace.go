package assistant

import (
	"context"
	"errors"
	"strconv"

	"github.com/nwverse/persona/server/internal/assistant/managedworkspace"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

func (t *PlanTask) nodeDispatchedWorkspace() bool {
	return t.Workspace != nil && t.Workspace.Mode == workspaceNew &&
		t.WorkspaceResolved != nil && t.WorkspaceResolved.OperationID != ""
}

func (t *PlanTask) usesPreparedWorkspace() bool {
	return t.backendWorkspace() || t.nodeDispatchedWorkspace()
}

// enginePathAllowed asks the node what previewDispatchedWorkspace will ask, before it, for a caller that would call the
// engine early: only a negative answer allows the engine path. A positive answer or a failed lookup leaves the
// decision to previewDispatchedWorkspace.
func (s *Service) enginePathAllowed(ctx context.Context, t *PlanTask) bool {
	support, err := s.managedWorkspace().Capabilities(ctx, t.Machine, "", t.Cwd)
	if err != nil {
		return managedworkspace.CapabilityUnsupported(err)
	}
	return !managedworkspace.SupportsDispatch(support)
}

func (s *Service) previewDispatchedWorkspace(ctx context.Context, t *PlanTask, resolved *TaskWorkspaceResolved) (bool, error) {
	id := firstNonEmpty(t.TodoID, t.ReuseTodo, t.ReservedTodoID)
	continuing := firstNonEmpty(t.Continues, t.ReuseTodo)
	hasTodo := t.TodoID != "" || t.ReuseTodo != ""
	hasRepository := t.cwdStatus != nil && t.cwdStatus.Path != ""
	draft, err := s.managedWorkspace().PreviewDispatch(ctx, t.Machine, t.Cwd, t.Workspace.Branch, t.Title, id, continuing, hasTodo, hasRepository)
	if err != nil {
		return false, err
	}
	if path := draft.ExistingPath(); path != "" {
		resolved.Path, resolved.Branch = path, t.Workspace.Branch
		resolved.Origin = repositorywire.WorkspaceOriginBorrowedLocal
	} else if plan := draft.Plan(); plan != nil {
		resolved.Path = plan.RootPath
		for _, repo := range plan.Repositories {
			resolved.Repositories = append(resolved.Repositories, BackendLaunchRepository{RepositoryPlan: repo})
		}
		if len(plan.Repositories) == 1 {
			resolved.Branch = plan.Repositories[0].TaskBranch
		}
	} else {
		return false, nil
	}
	t.dispatchedWorkspace = &draft
	return true, nil
}

func (t *PlanTask) dispatchedWorkspaceOperationID() string {
	return "op_" + taskworkspace.Hash([]string{t.TodoID, t.planID, strconv.Itoa(t.planIndex), "new"})[:24]
}

// A restart can land between saving the naming plan and updating the task.
// Read the frozen operation before probing the node or choosing a legacy checkout.
func (s *Service) recoverDispatchedWorkspace(ctx context.Context, t *PlanTask) error {
	if t.Workspace == nil || t.Workspace.Mode != workspaceNew || t.TodoID == "" || t.planID == "" || t.inPane != "" {
		return nil
	}
	if w := t.WorkspaceResolved; w != nil && (w.Created || w.Reused || w.OperationID != "") {
		return nil
	}
	if _, ok := s.store().(managedworkspace.PlanStore); !ok {
		return nil
	}
	err := s.resolveSavedBackendPlan(ctx, t, t.TodoID, t.dispatchedWorkspaceOperationID(), false)
	if problem, ok := errors.AsType[*taskworkspace.Problem](err); ok && problem.Code == "not_found" {
		return nil
	}
	return err
}

func (s *Service) admitDispatchedWorkspace(ctx context.Context, t *PlanTask) error {
	if t.planID == "" || t.TodoID == "" {
		return taskworkspace.Failure("invalid_input", "admission", "", "", "")
	}
	workspace := s.managedWorkspace()
	op := t.WorkspaceResolved.OperationID
	if op == "" {
		op = t.dispatchedWorkspaceOperationID()
		if err := workspace.FreezeDraft(ctx, t.TodoID, op, *t.dispatchedWorkspace); err != nil {
			return err
		}
		// Name the operation before any node side effect. A retry, including one
		// during a node rollback, must keep this choice and its frozen inputs.
		t.WorkspaceResolved.OperationID, t.MachinePolicy = op, machineFixed
		if err := s.patchPlanTask(ctx, t.planID, t.planIndex, func(pt *PlanTask) {
			pt.Workspace, pt.WorkspaceInferred = t.Workspace, t.WorkspaceInferred
			pt.WorkspaceResolved, pt.MachinePolicy = t.WorkspaceResolved, machineFixed
		}); err != nil {
			return err
		}
	}
	if err := s.resolveSavedBackendPlan(ctx, t, t.TodoID, op, false); err != nil {
		return err
	}
	support, err := workspace.Capabilities(ctx, t.Machine, op, t.Cwd)
	if err != nil {
		return err
	}
	if !managedworkspace.SupportsDispatch(support) {
		return taskworkspace.Failure("unsupported", "capability", op, "", t.Cwd)
	}
	head, err := workspace.TaskWorkspace(ctx, t.TodoID, "")
	if err != nil {
		return err
	}
	// The destination operation is already frozen. Check a different computer's head
	// before trying ordinary preparation, which only supports same-node handoff.
	if head != nil && head.OperationID != op && head.Plan.Source.MachineID != t.Machine &&
		(t.Continues != "" || t.ReuseTodo != "") && (head.State == "ready" || head.State == "cancelled" || head.State == "failed") {
		return s.prepareAcrossHosts(ctx, t, op, head)
	}
	if head != nil && (head.State == "failed" && head.Error != nil && head.Error.Code == "workspace_drift" ||
		(t.Continues != "" || t.ReuseTodo != "") && head.OperationID != op && (head.State == "ready" || head.State == "cancelled")) {
		if replaced, err := s.replaceDriftedDispatch(ctx, t, op, head); replaced || err != nil {
			return err
		}
	}
	err = s.admitPreparedTaskWorkspace(ctx, t, op)
	p, drifted := errors.AsType[*taskworkspace.Problem](err)
	if !drifted || p.Code != "workspace_drift" && (p.Code != "operation_conflict" || p.Stage != "manager") {
		return err
	}
	head, readErr := workspace.TaskWorkspace(ctx, t.TodoID, "")
	if readErr != nil {
		return readErr
	}
	if head != nil && (head.OperationID == p.OperationID || p.Code == "operation_conflict") {
		if replaced, replaceErr := s.replaceDriftedDispatch(ctx, t, op, head); replaced || replaceErr != nil {
			return replaceErr
		}
	}
	return err
}

func (s *Service) prepareAcrossHosts(ctx context.Context, t *PlanTask, op string, old *taskworkspace.Record) error {
	r, err := s.managedWorkspace().PrepareAcrossHosts(ctx, t.TodoID, op, old)
	if err != nil {
		return err
	}
	if r.Error != nil {
		return r.Error
	}
	return s.admitPreparedTaskWorkspace(ctx, t, op)
}

func (s *Service) replaceDriftedDispatch(ctx context.Context, t *PlanTask, op string, old *taskworkspace.Record) (bool, error) {
	workspace := s.managedWorkspace()
	replacement, err := workspace.PlanReplacement(ctx, t.TodoID, t.Machine, op, t.dispatchedWorkspaceOperationID(), old, t.Continues != "" || t.ReuseTodo != "")
	if err != nil || replacement == nil {
		return false, err
	}
	plan, replacementID := replacement.NamingPlan()
	applySavedBackendPlan(t, plan, replacementID)
	if err := s.patchPlanTask(ctx, t.planID, t.planIndex, func(pt *PlanTask) {
		pt.Cwd, pt.MachinePolicy, pt.WorkspaceResolved = t.Cwd, machineFixed, t.WorkspaceResolved
	}); err != nil {
		return false, err
	}
	r, err := workspace.PrepareReplacement(ctx, replacement)
	if err != nil {
		return false, err
	}
	if r.Error != nil {
		return false, r.Error
	}
	return true, s.admitPreparedTaskWorkspace(ctx, t, replacementID)
}
