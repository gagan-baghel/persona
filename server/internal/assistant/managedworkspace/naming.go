package managedworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

type PlanStore interface {
	TodoWorkspaceRules(context.Context, string) (repositorystore.WorkspaceRulesRecord, error)
	SetTodoWorkspaceRules(context.Context, string, int64, json.RawMessage) (repositorystore.WorkspaceRulesRecord, error)
	WorkspaceNamingPlan(context.Context, string, string) (*workspacenaming.Plan, error)
	WorkspaceNamingPlanForSave(context.Context, string, string) (*workspacenaming.Plan, error)
	SaveWorkspaceNamingPlan(context.Context, string, string, int64, workspacenaming.Plan) (*workspacenaming.Plan, error)
}

var _ PlanStore = (*repositorystore.Store)(nil)

type NamingRequest struct {
	machineID       string
	layout          repositorywire.Layout
	selectedRepoIDs []string
	workspaceRules  json.RawMessage
	operationID     string
}

func NewNamingRequest(operationID, machineID string, layout repositorywire.Layout, selectedRepoIDs []string, workspaceRules json.RawMessage) NamingRequest {
	return NamingRequest{operationID: operationID, machineID: machineID, layout: layout, selectedRepoIDs: selectedRepoIDs, workspaceRules: workspaceRules}
}

func (c Component) PreviewNaming(ctx context.Context, id string, in NamingRequest, sample bool) (workspacenaming.Preview, int64, error) {
	var empty workspacenaming.Preview
	if in.machineID == "" || in.layout != repositorywire.LayoutRoot && in.layout != repositorywire.LayoutContainer {
		return empty, 0, repositorywire.Problem("invalid")
	}
	if _, ok := c.host.Device(ctx, in.machineID); !ok {
		return empty, 0, repositorywire.Problem("not_found")
	}
	assistantRules, timezone, ok := c.host.NamingSettings(ctx)
	if !ok {
		return empty, 0, repositorywire.Problem("store_unavailable")
	}
	source := workspacenaming.Source{Manager: c.host.ManagerIdentity(), TodoID: id, MachineID: in.machineID, Timezone: timezone, PlannedAt: time.Now().UTC(), Layout: in.layout}
	var rules workspacenaming.Rules
	var revision int64
	if sample {
		source.TodoID = "todo_example"
		source.Title = "Example task"
		rows := []repositorywire.TaskRepository{}
		for _, name := range []string{"web", "api"} {
			identity, _ := repositorywire.Parse("https://github.com/example/"+name, "")
			rows = append(rows, repositorywire.TaskRepository{RepoID: name, RequestedRef: repositorywire.RequestedRef{Kind: "default"}, SourceSnapshot: repositorywire.SourceSnapshot{Identity: identity}})
			if in.layout == repositorywire.LayoutRoot {
				break
			}
		}
		ids := []string{}
		for _, row := range rows {
			ids = append(ids, row.RepoID)
		}
		source.Repositories, _ = repositorywire.Snapshot(source.Manager, source.TodoID, 0, rows, ids)
	} else {
		title, err := c.host.TaskTitle(ctx, id)
		if err != nil {
			return empty, 0, err
		}
		source.Title = title
		st, ok := c.host.Store().(PlanStore)
		if !ok {
			return empty, 0, repositorywire.Problem("store_unavailable")
		}
		record, err := st.TodoWorkspaceRules(ctx, id)
		if err != nil {
			return empty, 0, err
		}
		rules = record.Rules
		revision = record.Revision
		set, err := c.host.TaskRepositories(ctx, id, true)
		if err != nil {
			return empty, 0, err
		}
		if in.selectedRepoIDs == nil {
			return empty, 0, repositorywire.Problem("invalid")
		}
		source.Repositories, err = repositorywire.Snapshot(source.Manager, id, set.Revision, set.Repositories, in.selectedRepoIDs)
		if err != nil {
			return empty, 0, err
		}
	}
	if len(in.workspaceRules) > 0 {
		var err error
		rules, err = workspacenaming.Patch(rules, in.workspaceRules)
		if err != nil {
			return empty, 0, err
		}
	}
	source.Rules, source.RuleSources = workspacenaming.Effective(assistantRules, rules)
	// A sample edits the assistant layer, not task inheritance.
	if sample {
		assistant, err := workspacenaming.Patch(assistantRules, in.workspaceRules)
		if err != nil {
			return empty, 0, err
		}
		source.Rules, source.RuleSources = workspacenaming.Effective(assistant, workspacenaming.Rules{})
	}
	var preview workspacenaming.Preview
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := c.host.Call(callCtx, in.machineID, "workspace.naming.resolve", source, &preview); err != nil {
		return empty, 0, workspacenaming.Problem{Code: "node_unavailable", Field: "machine_id", Severity: "error"}
	}
	if preview.Plan != nil {
		if err := validateWorkspaceNamingPlan(*preview.Plan, source); err != nil {
			return empty, 0, err
		}
	}
	preview.Describe(source)
	preview.Sample = sample
	return preview, revision, nil
}

func validateWorkspaceNamingPlan(plan workspacenaming.Plan, source workspacenaming.Source) error {
	if err := workspacenaming.CheckPlan(plan); err != nil {
		return err
	}
	if source.Timezone == "" {
		source.Timezone = "UTC"
	}
	want, _ := json.Marshal(source)
	got, _ := json.Marshal(plan.Source)
	if !bytes.Equal(want, got) {
		return repositorywire.Problem("invalid")
	}
	return nil
}

// Plan reads a frozen naming plan without any Node or repository discovery.
func (c Component) Plan(ctx context.Context, id, op string) (*workspacenaming.Plan, error) {
	st, ok := c.host.Store().(PlanStore)
	if !ok {
		return nil, taskworkspace.Failure("store_unavailable", "plan", op, "", "")
	}
	plan, err := st.WorkspaceNamingPlan(ctx, id, op)
	if err != nil {
		return nil, err
	}
	if plan == nil {
		return nil, taskworkspace.Failure("not_found", "plan", op, "", "")
	}
	return plan, nil
}

func (c Component) ResolveSavedPlan(ctx context.Context, id, op, machine string, requireContainer bool) (*workspacenaming.Plan, error) {
	if id == "" || !workspacenaming.ValidOperationID(op) {
		return nil, taskworkspace.Failure("invalid_input", "plan", op, "", "")
	}
	plan, err := c.Plan(ctx, id, op)
	if err != nil {
		return nil, err
	}
	if requireContainer && plan.Source.Layout != repositorywire.LayoutContainer {
		return nil, fmt.Errorf("workspace.container requires a container layout plan (got %q): %w", plan.Source.Layout, taskworkspace.Failure("invalid_input", "plan", op, "", ""))
	}
	if plan.Source.MachineID != machine || plan.Source.Manager != c.host.ManagerIdentity() || plan.Source.TodoID != id {
		return nil, taskworkspace.Failure("identity_mismatch", "plan", op, "", "")
	}
	return plan, nil
}

// SaveNamingPlan is the explicit naming endpoint. It requires a full selection
// even on a retry, and returns preview diagnostics when naming is incomplete.
func (c Component) SaveNamingPlan(ctx context.Context, id string, in NamingRequest) (workspacenaming.Preview, error) {
	return c.freezeNamingPlan(ctx, id, in, true)
}

// EnsurePlan freezes the same plan for preparation. Omitted selectors mean
// "keep the frozen selection" and are only accepted for an existing operation.
func (c Component) EnsurePlan(ctx context.Context, id string, in NamingRequest) error {
	_, err := c.freezeNamingPlan(ctx, id, in, false)
	return err
}

func (c Component) freezeNamingPlan(ctx context.Context, id string, in NamingRequest, explicit bool) (workspacenaming.Preview, error) {
	var empty workspacenaming.Preview
	op := in.operationID
	if !workspacenaming.ValidOperationID(op) || len(in.workspaceRules) > 0 || (explicit && in.selectedRepoIDs == nil) {
		if explicit {
			return empty, repositorywire.Problem("invalid")
		}
		return empty, taskworkspace.Failure("invalid_input", "plan", op, "", "")
	}
	st, ok := c.host.Store().(PlanStore)
	if !ok {
		if explicit {
			return empty, repositorywire.Problem("store_unavailable")
		}
		return empty, taskworkspace.Failure("store_unavailable", "plan", op, "", "")
	}
	prior, err := st.WorkspaceNamingPlanForSave(ctx, id, op)
	if err != nil {
		return empty, err
	}
	if prior != nil {
		if !matchesNamingSelection(prior, in, explicit) {
			if explicit {
				return empty, repositorywire.Problem("revision_conflict")
			}
			return empty, taskworkspace.Failure("operation_conflict", "plan", op, "", "")
		}
		return workspacenaming.Preview{Plan: prior}, nil
	}
	preview, revision, err := c.PreviewNaming(ctx, id, in, false)
	if err != nil {
		return empty, err
	}
	if preview.Plan == nil {
		if explicit {
			return preview, nil
		}
		return empty, taskworkspace.Failure("naming_incomplete", "plan", op, "", "")
	}
	preview.Plan, err = st.SaveWorkspaceNamingPlan(ctx, id, op, revision, *preview.Plan)
	return preview, err
}

func matchesNamingSelection(plan *workspacenaming.Plan, in NamingRequest, explicit bool) bool {
	if (explicit || in.machineID != "") && in.machineID != plan.Source.MachineID ||
		(explicit || in.layout != "") && in.layout != plan.Source.Layout {
		return false
	}
	if in.selectedRepoIDs == nil {
		return true
	}
	ids := make([]string, 0, len(plan.Source.Repositories.Repositories))
	for _, repo := range plan.Source.Repositories.Repositories {
		ids = append(ids, repo.RepoID)
	}
	selected := slices.Clone(in.selectedRepoIDs)
	slices.Sort(ids)
	slices.Sort(selected)
	return slices.Equal(ids, selected)
}

// FreezeDraft saves the resolved single-task dispatch plan before the task
// stores the operation ID and contacts the Node to prepare it.
func (c Component) FreezeDraft(ctx context.Context, id, op string, draft DispatchDraft) error {
	st, ok := c.host.Store().(PlanStore)
	if !ok {
		return taskworkspace.Failure("store_unavailable", "plan", op, "", "")
	}
	_, err := st.SaveWorkspaceNamingPlan(ctx, id, op, draft.rulesRevision, *draft.plan)
	return err
}
