package managedworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/startfailure"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

type memoryWorkspaceStore struct {
	platform.Store
	plan   workspacenaming.Plan
	record *taskworkspace.Record
}

func (m *memoryWorkspaceStore) TodoWorkspaceRules(context.Context, string) (repositorystore.WorkspaceRulesRecord, error) {
	return repositorystore.WorkspaceRulesRecord{}, nil
}
func (m *memoryWorkspaceStore) SetTodoWorkspaceRules(context.Context, string, int64, json.RawMessage) (repositorystore.WorkspaceRulesRecord, error) {
	return repositorystore.WorkspaceRulesRecord{}, nil
}
func (m *memoryWorkspaceStore) WorkspaceNamingPlan(context.Context, string, string) (*workspacenaming.Plan, error) {
	cp := m.plan
	return &cp, nil
}
func (m *memoryWorkspaceStore) WorkspaceNamingPlanForSave(context.Context, string, string) (*workspacenaming.Plan, error) {
	cp := m.plan
	return &cp, nil
}
func (m *memoryWorkspaceStore) SaveWorkspaceNamingPlan(context.Context, string, string, int64, workspacenaming.Plan) (*workspacenaming.Plan, error) {
	cp := m.plan
	return &cp, nil
}
func (m *memoryWorkspaceStore) TaskWorkspace(context.Context, string, string) (*taskworkspace.Record, error) {
	if m.record == nil {
		return nil, nil
	}
	cp := *m.record
	return &cp, nil
}
func (m *memoryWorkspaceStore) BeginTaskWorkspace(_ context.Context, _, op, _ string, _ ...*taskworkspace.Record) (*taskworkspace.Record, error) {
	rec := &taskworkspace.Record{
		SchemaVersion: 1,
		WorkspaceID:   "ws_partial_diag",
		OperationID:   op,
		Plan:          m.plan,
		InputDigest:   taskworkspace.InputKey(m.plan),
		State:         "preparing",
		Revision:      1,
	}
	m.record = rec
	cp := *rec
	return &cp, nil
}
func (m *memoryWorkspaceStore) MutateTaskWorkspace(context.Context, string, string, int64, string, string) (*taskworkspace.Record, error) {
	cp := *m.record
	return &cp, nil
}
func (m *memoryWorkspaceStore) SaveTaskWorkspaceResult(_ context.Context, _, _ string, _ int64, result taskworkspace.Record) (*taskworkspace.Record, error) {
	result.Revision++
	m.record = &result
	cp := result
	return &cp, nil
}

func TestPrepareForAdmissionPreservesLocalObjectsMissingDiagnosticsAndGuidance(t *testing.T) {
	const (
		todoID   = "todo_partial_diag"
		opID     = "op_partial_diag"
		machine  = "box"
		repoPath = "/srv/example/partial-repo"
		wsRoot   = "/srv/example/ws/task-partial"
	)
	diagnostic := "Partial clone (promisor=true, partialclonefilter=blob:none) lacks local objects for main (offline prep, not corruption). " +
		"Batch-hydrate: cd " + repoPath + " && git rev-list --objects --no-walk --missing=print main -- | sed -n 's/^?//p' | xargs git fetch --no-tags origin; " +
		"for full fetches: git config --unset remote.origin.partialclonefilter; then retry."

	base := platformtest.NewBase(t)
	h := workspaceTestHost{FakeBase: base}
	plan := workspacenaming.Plan{
		RootPath: wsRoot,
		Source: workspacenaming.Source{
			Manager:   h.ManagerIdentity(),
			TodoID:    todoID,
			MachineID: machine,
			Layout:    repositorywire.LayoutRoot,
			Repositories: repositorywire.PreparationSnapshot{
				Repositories: []repositorywire.PreparationRepository{{
					RepoID:       "local",
					RequestedRef: repositorywire.RequestedRef{Kind: "branch", Value: "main"},
					Local:        &repositorywire.LocalCheckout{CommonDir: repoPath + "/.git", Commit: strings.Repeat("b", 40)},
				}},
			},
		},
		Repositories: []workspacenaming.RepositoryPlan{{
			RepoID: "local", RelativePath: ".", AbsolutePath: wsRoot, TaskBranch: "task/partial",
		}},
	}
	base.SetStore(&memoryWorkspaceStore{plan: plan})
	base.SetDevices(assistantwire.Device{ID: machine, Reachable: true})
	c := New(h)

	base.HandleCalls(func(_ context.Context, _ string, method string, _ any) (any, error) {
		switch method {
		case taskworkspace.MethodPrefix + "capabilities":
			return taskworkspace.Capabilities{Capability: taskworkspace.Capability, LocalGit: true, Start: true}, nil
		case taskworkspace.MethodPrefix + "prepare":
			p := taskworkspace.Failure("local_objects_missing", "worktree", opID, "local", wsRoot)
			p.Reason = diagnostic
			return taskworkspace.Record{
				WorkspaceID: "ws_partial_diag",
				OperationID: opID,
				Plan:        plan,
				State:       "failed",
				Error:       p,
			}, nil
		default:
			t.Fatalf("unexpected RPC method %q", method)
			return nil, nil
		}
	})

	_, err := c.PrepareForAdmission(t.Context(), todoID, opID, machine, wsRoot, false)
	if err == nil {
		t.Fatal("expected PrepareForAdmission to return local_objects_missing problem")
	}
	var problem *taskworkspace.Problem
	if !errors.As(err, &problem) {
		t.Fatalf("want *taskworkspace.Problem, got %T: %v", err, err)
	}
	if problem.Code != "local_objects_missing" || problem.Stage != "worktree" {
		t.Fatalf("unexpected problem metadata: %+v", problem)
	}
	full := err.Error()
	if !strings.HasPrefix(full, "task_workspace_local_objects_missing: ") {
		t.Fatalf("error code prefix changed: %q", full)
	}
	if n := utf8.RuneCountInString(full); n > proto.CodedStartErrorMax {
		t.Fatalf("full start failure detail (%d runes) exceeds CodedStartErrorMax (%d): %s", n, proto.CodedStartErrorMax, full)
	}
	for _, want := range []string{repoPath, "promisor=true", "partialclonefilter=blob:none", "xargs git fetch --no-tags origin", "git config --unset remote.origin.partialclonefilter"} {
		if !strings.Contains(full, want) {
			t.Errorf("admission error missing %q: %s", want, full)
		}
	}

	// Verify both main/leader and worker supervisor digests keep the full diagnostic and copyable hint.
	entry := prompts.SuperviseEntry{ID: todoID, Title: "Hydrate partial clone", Kind: "failed", Machine: machine, Detail: full}
	for name, rendered := range map[string]string{
		"assistant": prompts.RenderSupervise(prompts.Supervise{Entries: []prompts.SuperviseEntry{entry}}),
		"worker":    prompts.RenderWorkerSupervise([]prompts.SuperviseEntry{entry}),
	} {
		for _, want := range []string{"task_workspace_local_objects_missing", repoPath, "partialclonefilter=blob:none", "xargs git fetch --no-tags origin"} {
			if !strings.Contains(rendered, want) {
				t.Errorf("%s supervisor digest missing %q:\n%s", name, want, rendered)
			}
		}
	}

	// Verify supervisor reason formatting keeps repeated spaces in quoted paths and does not truncate long commands.
	spacedLongRepo := "/srv/my  team/" + strings.Repeat("nested-dir/", 30) + "partial  repo"
	longHydrate := "cd '" + spacedLongRepo + "' && git rev-list --objects --no-walk --missing=print main -- | sed -n 's/^?//p' | xargs git fetch --no-tags origin"
	longProblem := taskworkspace.Failure("local_objects_missing", "worktree", opID, "local", wsRoot)
	longProblem.Reason = "Partial clone (promisor=true, partialclonefilter=blob:none) lacks local objects for main (offline prep, not corruption). " +
		"Batch-hydrate: " + longHydrate + "; for full fetches: git config --unset remote.origin.partialclonefilter; then retry."
	formatted := startfailure.FormatReason(longProblem.Error(), false, longProblem)
	if !strings.Contains(formatted, longHydrate) || !strings.Contains(formatted, "git config --unset remote.origin.partialclonefilter") {
		t.Fatalf("supervisor start failure formatting corrupted or truncated command:\n%s", formatted)
	}
	if stored := startfailure.FormatStoredReason(formatted); stored != formatted {
		t.Fatalf("stuck-watch formatting corrupted or truncated command:\ngot:  %s\nwant: %s", stored, formatted)
	}
	longEntry := prompts.SuperviseEntry{ID: todoID, Title: "Hydrate spaced long path", Kind: "failed", Machine: machine, Detail: formatted}
	for name, rendered := range map[string]string{
		"assistant": prompts.RenderSupervise(prompts.Supervise{Entries: []prompts.SuperviseEntry{longEntry}}),
		"worker":    prompts.RenderWorkerSupervise([]prompts.SuperviseEntry{longEntry}),
	} {
		if !strings.Contains(rendered, longHydrate) {
			t.Errorf("%s supervisor digest corrupted spaced/long hydration command:\n%s", name, rendered)
		}
	}
}
