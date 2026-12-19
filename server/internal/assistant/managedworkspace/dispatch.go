package managedworkspace

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

// DispatchDraft is the outcome of probing a Node for a new dispatch. An empty
// draft leaves the caller on the legacy engine path. ExistingPath is a borrowed
// checkout and has no naming plan or managed operation.
type DispatchDraft struct {
	plan          *workspacenaming.Plan
	rulesRevision int64
	existingPath  string
}

func (d DispatchDraft) Plan() *workspacenaming.Plan { return d.plan }
func (d DispatchDraft) ExistingPath() string        { return d.existingPath }

// CapabilityUnsupported: the node answered that it prepares no task workspaces (an older node).
func CapabilityUnsupported(err error) bool {
	problem, ok := errors.AsType[*taskworkspace.Problem](err)
	return ok && problem.Code == "unsupported"
}

// SupportsDispatch: the node prepares a new dispatch's workspace itself.
func SupportsDispatch(support taskworkspace.Capabilities) bool {
	return support.Capability == taskworkspace.Capability && support.LocalGit && support.Start
}

// Preview a new dispatch without allocating a path. Only a negative capability
// answer permits the engine path. A failed lookup can be retried on the same node.
func (c Component) PreviewDispatch(ctx context.Context, machine, cwd, branch, title, id, continuationID string, hasTodo, hasRepository bool) (DispatchDraft, error) {
	var sourceHead *taskworkspace.Record
	if continuationID != "" {
		if st, ok := c.host.Store().(OperationStore); ok {
			head, err := st.TaskWorkspace(ctx, continuationID, "")
			if err != nil {
				return DispatchDraft{}, err
			}
			if head != nil && head.Plan.Source.MachineID != machine && head.State != "removed" {
				sourceHead = head
			}
		}
	}
	support, err := c.Capabilities(ctx, machine, "", cwd)
	if err != nil {
		if sourceHead == nil && CapabilityUnsupported(err) {
			return DispatchDraft{}, nil
		}
		return DispatchDraft{}, err
	}
	if !SupportsDispatch(support) {
		if sourceHead != nil {
			return DispatchDraft{}, taskworkspace.Failure("unsupported", "capability", "", "", cwd)
		}
		return DispatchDraft{}, nil
	}
	naming, ok := c.host.Store().(PlanStore)
	if !ok {
		return DispatchDraft{}, taskworkspace.Failure("store_unavailable", "plan", "", "", "")
	}
	assistantRules, timezone, ok := c.host.NamingSettings(ctx)
	if !ok {
		return DispatchDraft{}, taskworkspace.Failure("store_unavailable", "plan", "", "", "")
	}
	source := workspacenaming.Source{
		Manager: c.host.ManagerIdentity(), TodoID: id, Title: title, MachineID: machine,
		Timezone: timezone, PlannedAt: time.Now().UTC(), Layout: repositorywire.LayoutContainer, TaskBranch: branch,
	}
	var rules workspacenaming.Rules
	var rulesRevision int64
	var set repositorywire.TaskSet
	if hasTodo {
		savedTitle, err := c.host.TaskTitle(ctx, id)
		if err != nil {
			return DispatchDraft{}, err
		}
		source.Title = textfmt.FirstNonEmpty(savedTitle, title)
		rec, err := naming.TodoWorkspaceRules(ctx, id)
		if err != nil {
			return DispatchDraft{}, err
		}
		rules, rulesRevision = rec.Rules, rec.Revision
		set, err = c.host.TaskRepositories(ctx, id, false)
		if err != nil {
			return DispatchDraft{}, err
		}
	}
	source.Rules, source.RuleSources = workspacenaming.Effective(assistantRules, rules)
	var selected []string
	for _, row := range set.Repositories {
		if row.SourceSnapshot.CloneURL != "" && AutomaticRepository(row) {
			selected = append(selected, row.RepoID)
		}
	}
	if len(selected) == 0 {
		var local taskworkspace.LocalSource
		if err := c.host.Call(ctx, machine, taskworkspace.LocalSourceMethod,
			taskworkspace.LocalSourceRequest{Cwd: cwd, TaskBranch: branch}, &local); err != nil {
			return DispatchDraft{}, err
		}
		if local.Error != "" {
			return DispatchDraft{}, taskworkspace.Failure(string(local.Error), "source", "", "", cwd)
		}
		if local.ExistingPath != "" {
			if sourceHead != nil {
				return DispatchDraft{}, taskworkspace.Failure("resource_conflict", "plan", "", "", local.ExistingPath)
			}
			if branch == "" || !proto.NodeAbs(local.ExistingPath) {
				return DispatchDraft{}, taskworkspace.Failure("result_mismatch", "plan", "", "", local.ExistingPath)
			}
			return DispatchDraft{existingPath: local.ExistingPath}, nil
		}
		if local.Repository != nil {
			source.Layout = repositorywire.LayoutRoot
			source.Repositories, err = repositorywire.LocalSnapshot(source.Manager, id, *local.Repository)
		} else {
			if hasRepository || branch != "" {
				return DispatchDraft{}, taskworkspace.Failure("source_unavailable", "source", "", "", cwd)
			}
			if !support.EmptyRepositories {
				if sourceHead != nil {
					return DispatchDraft{}, taskworkspace.Failure("unsupported", "capability", "", "", cwd)
				}
				return DispatchDraft{}, nil
			}
			source.Repositories, err = repositorywire.Snapshot(source.Manager, id, set.Revision, nil, nil)
		}
	} else {
		if len(selected) == 1 {
			source.Layout = repositorywire.LayoutRoot
		}
		source.Repositories, err = repositorywire.Snapshot(source.Manager, id, set.Revision, set.Repositories, selected)
	}
	if err != nil {
		return DispatchDraft{}, err
	}
	if sourceHead != nil {
		// A task that later returns to its first computer needs a distinct path
		// and default branch because the first checkout is still there.
		suffix := "-retry-" + taskworkspace.Hash(sourceHead.OperationID)[:10]
		source.Rules.TaskDirectoryTemplate += suffix
		if source.TaskBranch == "" && len(source.Repositories.Repositories) > 0 {
			source.Rules.BranchTemplate += suffix
		}
	}
	var preview workspacenaming.Preview
	if err := c.host.Call(ctx, machine, "workspace.naming.resolve", source, &preview); err != nil {
		return DispatchDraft{}, taskworkspace.Failure("node_unavailable", "plan", "", "", "")
	}
	if preview.Plan == nil {
		var codes []string
		for _, diagnostic := range preview.Diagnostics {
			if diagnostic.Severity == "error" {
				codes = append(codes, diagnostic.Code)
			}
		}
		return DispatchDraft{}, fmt.Errorf("workspace naming failed (%s): %w", strings.Join(codes, ", "), taskworkspace.Failure("naming_incomplete", "plan", "", "", ""))
	}
	if err := validateWorkspaceNamingPlan(*preview.Plan, source); err != nil {
		return DispatchDraft{}, err
	}
	return DispatchDraft{plan: preview.Plan, rulesRevision: rulesRevision}, nil
}

// AutomaticRepository reports whether a saved row can supply a workspace without an explicit repo selection.
func AutomaticRepository(row repositorywire.TaskRepository) bool {
	if row.CatalogState == "unlisted" || strings.HasPrefix(row.RepoID, "linked_") {
		return false
	}
	if row.BindingOrigin != repositorywire.RepositoryBindingUnknown {
		return row.BindingOrigin == repositorywire.RepositoryBindingExplicit
	}
	// Older catalog-matched imports have no origin marker. A default row containing only reference links is treated
	// as context. A configured ref or alias identifies workspace intent, and explicit binding records it on save.
	return row.DirectoryAlias != "" || row.RequestedRef.Kind != "default" || len(row.Links) == 0 ||
		slices.ContainsFunc(row.Links, func(link repositorywire.TaskLink) bool { return link.Role != repositorywire.LinkRoleReference })
}

// PreviewContainer resolves the workspace for selected repositories before
// task admission. Repository bindings are committed by the task before freezing.
func (c Component) PreviewContainer(ctx context.Context, existingID, previewTodoID, title string, in NamingRequest) (*workspacenaming.Plan, error) {
	namingStore, ok := c.host.Store().(PlanStore)
	if !ok {
		return nil, taskworkspace.Failure("store_unavailable", "plan", in.operationID, "", "")
	}
	if _, ok := c.host.Store().(OperationStore); !ok {
		return nil, taskworkspace.Failure("store_unavailable", "plan", in.operationID, "", "")
	}
	if previewTodoID == "" {
		return nil, taskworkspace.Failure("invalid_input", "plan", in.operationID, "", "")
	}
	if in.operationID != "" {
		prior, err := namingStore.WorkspaceNamingPlanForSave(ctx, previewTodoID, in.operationID)
		if err != nil {
			return nil, err
		}
		if prior != nil {
			if existingID == "" || !matchesNamingSelection(prior, in, true) ||
				prior.Source.Manager != c.host.ManagerIdentity() || prior.Source.TodoID != existingID {
				return nil, taskworkspace.Failure("operation_conflict", "plan", in.operationID, "", "")
			}
			return prior, nil
		}
	}
	if _, ok := c.host.Device(ctx, in.machineID); !ok {
		return nil, taskworkspace.Failure("node_unavailable", "plan", in.operationID, "", "")
	}
	assistantRules, timezone, ok := c.host.NamingSettings(ctx)
	if !ok {
		return nil, taskworkspace.Failure("store_unavailable", "plan", in.operationID, "", "")
	}
	var (
		rows  []repositorywire.TaskRepository
		rev   int64
		rules workspacenaming.Rules
	)
	if existingID != "" {
		savedTitle, err := c.host.TaskTitle(ctx, existingID)
		if err != nil {
			return nil, err
		}
		title = textfmt.FirstNonEmpty(savedTitle, title)
		rec, err := namingStore.TodoWorkspaceRules(ctx, existingID)
		if err != nil {
			return nil, err
		}
		rules = rec.Rules
		set, err := c.host.TaskRepositories(ctx, existingID, true)
		if err != nil {
			return nil, err
		}
		rev = set.Revision
		inputs, added := MergeContainerInputs(set.Repositories, in.selectedRepoIDs)
		if !added {
			rows = set.Repositories
		} else {
			catalog, err := c.host.RepositoryCatalog(ctx)
			if err != nil {
				return nil, err
			}
			rows, err = repositorywire.Bind(set.Repositories, inputs, catalog)
			if err != nil {
				return nil, err
			}
		}
	} else {
		catalog, err := c.host.RepositoryCatalog(ctx)
		if err != nil {
			return nil, err
		}
		inputs, _ := MergeContainerInputs(nil, in.selectedRepoIDs)
		rows, err = repositorywire.Bind(nil, inputs, catalog)
		if err != nil {
			return nil, err
		}
	}
	snapshot, err := repositorywire.Snapshot(c.host.ManagerIdentity(), previewTodoID, rev, rows, in.selectedRepoIDs)
	if err != nil {
		return nil, err
	}
	source := workspacenaming.Source{
		Manager:      c.host.ManagerIdentity(),
		TodoID:       previewTodoID,
		Title:        textfmt.FirstNonEmpty(title, "Task"),
		MachineID:    in.machineID,
		Timezone:     timezone,
		PlannedAt:    time.Now().UTC(),
		Layout:       repositorywire.LayoutContainer,
		Repositories: snapshot,
	}
	source.Rules, source.RuleSources = workspacenaming.Effective(assistantRules, rules)
	var preview workspacenaming.Preview
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := c.host.Call(callCtx, in.machineID, "workspace.naming.resolve", source, &preview); err != nil {
		return nil, fmt.Errorf("resolve container workspace on %s: %w", in.machineID, taskworkspace.Failure("node_unavailable", "plan", in.operationID, "", ""))
	}
	if preview.Plan == nil {
		repoID := ""
		codes := make([]string, 0, len(preview.Diagnostics))
		for _, d := range preview.Diagnostics {
			if d.Severity == "error" {
				if repoID == "" {
					repoID = d.RepoID
				}
				codes = append(codes, d.Code)
			}
		}
		problem := taskworkspace.Failure("naming_incomplete", "plan", in.operationID, repoID, "")
		if len(codes) > 0 {
			return nil, fmt.Errorf("container workspace naming failed (%s): %w", strings.Join(codes, ", "), problem)
		}
		return nil, problem
	}
	if err := validateWorkspaceNamingPlan(*preview.Plan, source); err != nil {
		return nil, err
	}
	return preview.Plan, nil
}

func MergeContainerInputs(existing []repositorywire.TaskRepository, selected []string) ([]repositorywire.TaskInput, bool) {
	present := make(map[string]bool, len(existing))
	inputs := make([]repositorywire.TaskInput, 0, len(existing)+len(selected))
	for _, row := range existing {
		present[row.RepoID] = true
		inputs = append(inputs, repositorywire.TaskInput{
			RepoID:         row.RepoID,
			DirectoryAlias: row.DirectoryAlias,
			RequestedRef:   row.RequestedRef,
		})
	}
	added := false
	for _, id := range selected {
		if present[id] {
			continue
		}
		present[id] = true
		added = true
		inputs = append(inputs, repositorywire.TaskInput{RepoID: id})
	}
	return inputs, added
}
