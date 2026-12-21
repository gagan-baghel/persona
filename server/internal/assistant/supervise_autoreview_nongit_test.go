//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/codereview"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

const (
	nonGitWorkspace              = "/workspace/project"
	nonGitNotesDir               = "/workspace/ops-notes"
	methodReviewFsTaskList       = "fs.task.list"
	methodReviewFsList           = "fs.list"
	methodReviewFsStat           = "fs.stat"
	methodReviewWorkspaceResolve = "workspace.resolve"
)

type reviewDirEntry struct {
	Name       string `json:"name"`
	Dir        bool   `json:"dir"`
	Symlink    bool   `json:"symlink,omitempty"`
	LinkTarget string `json:"link_target,omitempty"`
	LinkBroken bool   `json:"link_broken,omitempty"`
}

type reviewDirList struct {
	Path      string           `json:"path"`
	Entries   []reviewDirEntry `json:"entries"`
	Truncated bool             `json:"truncated"`
}

func reviewDirListHandler(path string, entries ...reviewDirEntry) nodeAnswer {
	return func(_ string, _ json.RawMessage) (any, error) {
		return reviewDirList{Path: path, Entries: entries}, nil
	}
}

func nonGitErr() error {
	return &rpc.Error{Code: proto.CodeNotGit, Message: "not a Git repository"}
}

func reviewDiffIn(root string, paths ...string) proto.GitReview {
	files := make([]proto.GitReviewFile, 0, len(paths))
	for _, p := range paths {
		files = append(files, proto.GitReviewFile{
			Path: p, Status: "modified", Added: 2,
			Hunks: []proto.GitHunk{{OldStart: 1, NewStart: 1, Lines: []string{" package svc", "+var fixed = true"}}},
		})
	}
	return proto.GitReview{
		Root: root, Scope: proto.ReviewBranch,
		Base:  proto.GitReviewBase{Short: "1a2b3c4", Subject: "base"},
		Files: files,
	}
}

func nonGitReviewWorker(dir, status string) proto.Session {
	return proto.Session{
		SessionID: "s1", MachineID: "box", Cwd: dir, WorkspaceCwd: dir, Agent: "claude",
		Status: status, UpdatedAt: time.Now(),
	}
}

func nonGitAutoReviewTask(t *testing.T, store Store, dir, mode string, repos []BackendLaunchRepository) (*Service, *fakeHub, Todo, *reviewNode) {
	t.Helper()
	s, f, todo := newSupervisedServiceOn(t, store)
	waitFor(t, "initial task start settled", func() bool { return s.taskStarting.Load() == 0 })
	editReviewPlan(t, s, todo, func(task *PlanTask) {
		task.Cwd = dir
		task.Readonly = false
		ws := &TaskWorkspace{Mode: mode}
		res := &TaskWorkspaceResolved{
			Machine: "box", Path: dir, Repositories: repos,
		}
		switch mode {
		case workspaceContainer:
			ws.Container = &ContainerWorkspaceSelection{OperationID: "op_container1"}
			res.OperationID = "op_container1"
			res.BackendWorkspaceID = "ws_container1"
		case workspaceScratch, workspaceNew:
			res.Created = true
		case workspaceExisting:
			ws.Existing = dir
			task.WorkspaceInferred = false
		}
		task.Workspace = ws
		task.WorkspaceResolved = res
	})
	if mode == workspaceExisting {
		s.releaseWorkspaceClaimsOnly(todo.ID)
		failSupervisionIf(t, !s.preclaimWorkspace(t.Context(), "box", dir, todo.ID), "could not claim existing non-git workspace %q", dir)
	}
	setReviewWorkMode(t, s, todo, assistantwire.WorkModeExecute)
	reviewConfigured(f)
	n := &reviewNode{}
	withReviewNode(f, n)
	f.mu.Lock()
	f.nodes["worktree.status"] = func(_ string, raw json.RawMessage) (any, error) {
		var in struct{ Cwd string }
		_ = json.Unmarshal(raw, &in)
		if proto.NodeKey(in.Cwd) == proto.NodeKey(dir) {
			return proto.WorktreeStatus{}, nil
		}
		return proto.WorktreeStatus{Path: in.Cwd, Worktree: true, Ours: true, Root: "/code/main"}, nil
	}
	f.mu.Unlock()
	f.setSessions("box", nonGitReviewWorker(dir, proto.StatusDone))
	return s, f, todo, n
}

func countAutoReviewCalls(f *fakeHub, method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if call.Method == method {
			n++
		}
	}
	return n
}

// Fast path: when run.Cwd is already a Git repository, zero discovery RPCs run.
func TestAutoReviewFastPathNoExtraDiscoveryCalls(t *testing.T) {
	s, f, todo, n := supervisedReview(t)
	a := autoReviewOf(s, todo.ID)
	failSupervisionIf(t, a.RepoRoot != "" || len(a.OtherRepos) != 0, "fast path populated discovery metadata: %+v", a)
	if got := countAutoReviewCalls(f, methodReviewFsTaskList); got != 0 {
		t.Fatalf("fast path called fs.task.list %d times, want 0", got)
	}
	if got := countAutoReviewCalls(f, methodReviewFsList); got != 0 {
		t.Fatalf("fast path called fs.list %d times, want 0", got)
	}
	if got := countAutoReviewCalls(f, "git.review"); got != 1 {
		t.Fatalf("fast path called git.review %d times, want 1", got)
	}
	n.answer(f, a.SessionID, "No findings.\n<review-findings count=\"0\" blocking=\"0\"/>")
	s.autoReviewTurnEnded(t.Context(), "box", a.SessionID)
	if v := todoNow(s, todo.ID).Supervision; v.State != reviewPending || v.AutoReview.State != autoClean {
		t.Fatalf("fast path failed to finish cleanly: %+v", v)
	}
}

// Ownership admission guard (#21624): workspaceNone, unprepared scratch, and unclaimed existing
// non-git directories are refused with whyReviewNoOwner (no git.review / snapshot / failed banner).
func TestAutoReviewNonGitOwnershipGuards(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, s *Service, todo Todo)
	}{
		{
			name: "workspaceNone refused without ownership",
			setup: func(t *testing.T, s *Service, todo Todo) {
				editReviewPlan(t, s, todo, func(task *PlanTask) {
					task.Workspace = &TaskWorkspace{Mode: workspaceNone}
					task.WorkspaceInferred = true
					task.WorkspaceResolved = &TaskWorkspaceResolved{Machine: "box", Path: nonGitWorkspace}
				})
			},
		},
		{
			name: "unprepared workspaceScratch refused",
			setup: func(t *testing.T, s *Service, todo Todo) {
				editReviewPlan(t, s, todo, func(task *PlanTask) {
					task.Workspace = &TaskWorkspace{Mode: workspaceScratch}
					task.WorkspaceResolved = &TaskWorkspaceResolved{Machine: "box", Path: nonGitWorkspace}
				})
			},
		},
		{
			name: "unclaimed workspaceExisting refused",
			setup: func(t *testing.T, s *Service, todo Todo) {
				editReviewPlan(t, s, todo, func(task *PlanTask) {
					task.Workspace = &TaskWorkspace{Mode: workspaceExisting, Existing: nonGitWorkspace}
					task.WorkspaceInferred = false
					task.WorkspaceResolved = &TaskWorkspaceResolved{Machine: "box", Path: nonGitWorkspace}
				})
				s.releaseWorkspaceClaimsOnly(todo.ID)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, todo, _ := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceScratch, nil)
			tc.setup(t, s, todo)

			s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
			v := todoNow(s, todo.ID).Supervision
			failSupervisionIf(t, v.State != reviewPending || v.AutoReview != nil, "unowned non-git workspace entered automatic review: %+v", v)
			assertNoAutoReviewCalls(t, f)
			waitFor(t, "no-owner skip notice without not-a-git-repo failure", func() bool {
				return slices.ContainsFunc(f.notices(), func(msg string) bool {
					return strings.Contains(msg, "独占归属") && !strings.Contains(msg, "not a Git repository")
				})
			})
		})
	}
}

// Priority 1: bound container/workspace repositories on the same machine resolve without scanning children.
func TestAutoReviewNonGitParentBoundWorkspaceRepo(t *testing.T) {
	serviceA := nonGitWorkspace + "/service-a"
	serviceB := nonGitWorkspace + "/service-b"

	t.Run("WorkspaceResolved repositories", func(t *testing.T) {
		repos := []BackendLaunchRepository{
			{RepositoryPlan: workspacenaming.RepositoryPlan{RepoID: "repo_a", RelativePath: "service-a", AbsolutePath: serviceA}, ResolvedCommit: "aaa111"},
			{RepositoryPlan: workspacenaming.RepositoryPlan{RepoID: "repo_b", RelativePath: "service-b", AbsolutePath: serviceB}, ResolvedCommit: "bbb222"},
		}
		s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceContainer, repos)
		f.mu.Lock()
		// Bound linked worktrees need Worktree=true and Root!=Path, not Ours=true.
		f.nodes["worktree.status"] = func(_ string, raw json.RawMessage) (any, error) {
			var in struct{ Cwd string }
			_ = json.Unmarshal(raw, &in)
			if proto.NodeKey(in.Cwd) == proto.NodeKey(nonGitWorkspace) {
				return proto.WorktreeStatus{}, nil
			}
			return proto.WorktreeStatus{Path: in.Cwd, Worktree: true, Ours: false, Root: "/code/main"}, nil
		}
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			switch proto.NodeKey(req.Cwd) {
			case proto.NodeKey(nonGitWorkspace):
				return nil, nonGitErr()
			case proto.NodeKey(serviceA):
				return reviewDiffIn(serviceA, "api/handler.go"), nil
			case proto.NodeKey(serviceB):
				return reviewDiffIn(serviceB), nil
			default:
				return nil, nonGitErr()
			}
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Implemented handler"}, nil)
		waitFor(t, "reviewer started for bound repo", func() bool { return autoReviewOf(s, todo.ID).SessionID != "" })

		if got := countAutoReviewCalls(f, methodReviewFsTaskList); got != 0 {
			t.Fatalf("Priority 1 should not call fs.task.list, got %d", got)
		}
		if len(n.snapshots) != 1 || n.snapshots[0]["cwd"] != serviceA {
			t.Fatalf("snapshot cwd = %v, want %q", n.snapshots, serviceA)
		}
		a := autoReviewOf(s, todo.ID)
		failSupervisionIf(t, a.Cwd != nonGitWorkspace || a.RepoRoot != serviceA || len(a.OtherRepos) != 0, "auto review metadata = %+v", a)
		starts := startsOf(f)
		prompt, _ := starts[len(starts)-1]["prompt"].(string)
		failSupervisionIf(t, !strings.Contains(prompt, "api/handler.go"), "reviewer prompt missing diff:\n%s", prompt)
		for _, leaked := range []string{nonGitWorkspace, serviceA} {
			failSupervisionIf(t, strings.Contains(prompt, leaked), "reviewer prompt leaked workspace path %q:\n%s", leaked, prompt)
		}

		n.answer(f, a.SessionID, "1. P1 api/handler.go:2 missing validation\n<review-findings count=\"1\" blocking=\"1\"/>")
		s.autoReviewTurnEnded(t.Context(), "box", a.SessionID)
		v := todoNow(s, todo.ID).Supervision
		if v.State != reviewRework || v.Round != 1 || v.AutoReview.State != autoBlocking || len(sentToAgent(f)) != 1 {
			t.Fatalf("blocking finding did not trigger rework: state=%q round=%d run=%+v sends=%d", v.State, v.Round, v.AutoReview, len(sentToAgent(f)))
		}
	})

	t.Run("task_workspaces store record skips Removed repos", func(t *testing.T) {
		st := newContainerWorkspaceMemStore()
		removedCheckout := "/wt/service-removed/task-1"
		boundCheckout := "/wt/service-a/task-1"
		s, f, todo, n := nonGitAutoReviewTask(t, st, nonGitWorkspace, workspaceScratch, []BackendLaunchRepository{
			{
				RepositoryPlan: workspacenaming.RepositoryPlan{RepoID: "repo_removed", RelativePath: "service-removed", AbsolutePath: removedCheckout},
				ResolvedCommit: "deadbeef",
			},
		})
		st.wmu.Lock()
		st.workspaces["op_ws1"] = &taskworkspace.Record{
			OperationID: "op_ws1", State: "ready",
			Plan: workspacenaming.Plan{
				RootPath: nonGitWorkspace,
				Source:   workspacenaming.Source{Manager: s.managerIdentity(), TodoID: todo.ID, MachineID: "box"},
				Repositories: []workspacenaming.RepositoryPlan{
					{RepoID: "repo_removed", RelativePath: "service-removed", AbsolutePath: removedCheckout},
					{RepoID: "repo_a", RelativePath: "service-a", AbsolutePath: boundCheckout},
				},
			},
			Repositories: []taskworkspace.Instance{
				{RepoID: "repo_removed", Path: removedCheckout, State: "removed", Removed: true},
				{RepoID: "repo_a", Path: boundCheckout, State: "ready"},
			},
		}
		st.heads[todo.ID] = "op_ws1"
		st.wmu.Unlock()

		var probed []string
		f.mu.Lock()
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			probed = append(probed, req.Cwd)
			if proto.NodeKey(req.Cwd) == proto.NodeKey(boundCheckout) {
				return reviewDiffIn(boundCheckout, "pkg/store.go"), nil
			}
			return nil, nonGitErr()
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Updated store"}, nil)
		waitFor(t, "reviewer started from task_workspaces", func() bool { return autoReviewOf(s, todo.ID).SessionID != "" })
		f.mu.Lock()
		gotProbed := slices.Clone(probed)
		f.mu.Unlock()
		failSupervisionIf(t, slices.Contains(gotProbed, removedCheckout), "removed task_workspaces repo %q was re-added and probed: %v", removedCheckout, gotProbed)
		if len(n.snapshots) != 1 || n.snapshots[0]["cwd"] != boundCheckout {
			t.Fatalf("snapshot cwd = %v, want %q", n.snapshots, boundCheckout)
		}
		if a := autoReviewOf(s, todo.ID); a.RepoRoot != boundCheckout {
			t.Fatalf("RepoRoot = %q, want %q", a.RepoRoot, boundCheckout)
		}
	})
}

// Bound workspaces belonging to another machine must never be probed on run.MachineID.
func TestAutoReviewNonGitParentBoundRepoCrossMachineIgnored(t *testing.T) {
	st := newContainerWorkspaceMemStore()
	otherPath := "/wt/remote-only/service-a"
	s, f, todo, _ := nonGitAutoReviewTask(t, st, nonGitNotesDir, workspaceScratch, nil)
	st.wmu.Lock()
	st.workspaces["op_other"] = &taskworkspace.Record{
		OperationID: "op_other", State: "ready",
		Plan: workspacenaming.Plan{
			RootPath: "/other",
			Source:   workspacenaming.Source{Manager: s.managerIdentity(), TodoID: todo.ID, MachineID: "other-box"},
			Repositories: []workspacenaming.RepositoryPlan{
				{RepoID: "repo_remote", AbsolutePath: otherPath},
			},
		},
		Repositories: []taskworkspace.Instance{{RepoID: "repo_remote", Path: otherPath, State: "ready"}},
	}
	st.heads[todo.ID] = "op_other"
	st.wmu.Unlock()

	var probed []string
	f.mu.Lock()
	f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
		var req proto.GitReviewRequest
		_ = json.Unmarshal(raw, &req)
		probed = append(probed, req.Cwd)
		return nil, nonGitErr()
	}
	f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitNotesDir, reviewDirEntry{Name: "notes.md", Dir: false})
	f.mu.Unlock()

	s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
	waitFor(t, "skipped non-code review", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
	f.mu.Lock()
	gotProbed := slices.Clone(probed)
	f.mu.Unlock()
	failSupervisionIf(t, slices.Contains(gotProbed, otherPath), "probed another machine's workspace path %q on box: %v", otherPath, gotProbed)
	if a := autoReviewOf(s, todo.ID); a.State != autoSkipped {
		t.Fatalf("expected autoSkipped, got %+v", a)
	}
}

// Main checkouts, .git symlinks, and forged gitdir: foreign worktrees must be refused (never snapshotted or autoSkipped).
func TestAutoReviewNonGitLinkedWorktreeAndDotGitSecurity(t *testing.T) {
	serviceA := nonGitWorkspace + "/service-a"

	t.Run("Priority 2 main checkout rejected as whyReviewMain", func(t *testing.T) {
		s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceExisting, nil)
		f.mu.Lock()
		f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, reviewDirEntry{Name: "service-a", Dir: true})
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			if proto.NodeKey(req.Cwd) == proto.NodeKey(serviceA) {
				return reviewDiffIn(serviceA, "main.go"), nil
			}
			return nil, nonGitErr()
		}
		f.nodes["worktree.status"] = func(_ string, raw json.RawMessage) (any, error) {
			var in struct{ Cwd string }
			_ = json.Unmarshal(raw, &in)
			if proto.NodeKey(in.Cwd) == proto.NodeKey(nonGitWorkspace) {
				return proto.WorktreeStatus{}, nil
			}
			return proto.WorktreeStatus{Path: in.Cwd, Worktree: false}, nil
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
		waitFor(t, "main checkout rejected", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
		if a := autoReviewOf(s, todo.ID); a.State != autoFailed || a.Error != whyReviewMain {
			t.Fatalf("got %+v, want failed with %q", a, whyReviewMain)
		}
		if len(n.snapshots) != 0 || len(startsOf(f)) != 1 {
			t.Fatalf("main checkout was snapshotted or reviewed: snapshots=%v starts=%d", n.snapshots, len(startsOf(f)))
		}
	})

	t.Run("Priority 1 bound main checkout rejected as whyReviewMain", func(t *testing.T) {
		repos := []BackendLaunchRepository{
			{RepositoryPlan: workspacenaming.RepositoryPlan{RepoID: "repo_a", RelativePath: "service-a", AbsolutePath: serviceA}, ResolvedCommit: "aaa111"},
		}
		s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceContainer, repos)
		f.mu.Lock()
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			if proto.NodeKey(req.Cwd) == proto.NodeKey(serviceA) {
				return reviewDiffIn(serviceA, "main.go"), nil
			}
			return nil, nonGitErr()
		}
		f.nodes["worktree.status"] = func(_ string, raw json.RawMessage) (any, error) {
			var in struct{ Cwd string }
			_ = json.Unmarshal(raw, &in)
			if proto.NodeKey(in.Cwd) == proto.NodeKey(nonGitWorkspace) {
				return proto.WorktreeStatus{}, nil
			}
			return proto.WorktreeStatus{Path: in.Cwd, Worktree: false}, nil
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
		waitFor(t, "bound main checkout rejected", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
		if a := autoReviewOf(s, todo.ID); a.State != autoFailed || a.Error != whyReviewMain {
			t.Fatalf("got %+v, want failed with %q", a, whyReviewMain)
		}
		if len(n.snapshots) != 0 {
			t.Fatalf("bound main checkout snapshotted: %v", n.snapshots)
		}
	})

	t.Run("dot-git symlink rejected before git.review", func(t *testing.T) {
		s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceScratch, nil)
		var probed []string
		f.mu.Lock()
		f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, reviewDirEntry{Name: "service-a", Dir: true})
		f.nodes[methodReviewFsStat] = func(_ string, raw json.RawMessage) (any, error) {
			var req struct{ Paths []string }
			_ = json.Unmarshal(raw, &req)
			stats := make([]map[string]any, 0, len(req.Paths))
			for _, p := range req.Paths {
				if strings.HasSuffix(p, "/.git") {
					stats = append(stats, map[string]any{"path": p, "kind": "dir", "symlink": true, "link_target": "/outside/secret/.git", "link_real": "/outside/secret/.git"})
				} else {
					stats = append(stats, map[string]any{"path": p, "kind": "dir"})
				}
			}
			return map[string]any{"stats": stats}, nil
		}
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			probed = append(probed, req.Cwd)
			return nil, nonGitErr()
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
		waitFor(t, "dot-git symlink rejected", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
		f.mu.Lock()
		gotProbed := slices.Clone(probed)
		f.mu.Unlock()
		failSupervisionIf(t, slices.Contains(gotProbed, serviceA), "git.review ran on directory with symlink .git: %v", gotProbed)
		if a := autoReviewOf(s, todo.ID); a.State != autoFailed || a.Error != whyReviewUnknown {
			t.Fatalf("got %+v, want failed with %q", a, whyReviewUnknown)
		}
		if len(n.snapshots) != 0 {
			t.Fatalf("symlink .git repo snapshotted: %v", n.snapshots)
		}
	})

	t.Run("forged gitdir foreign worktree rejected on Priority 2", func(t *testing.T) {
		s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceScratch, nil)
		f.mu.Lock()
		f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, reviewDirEntry{Name: "service-a", Dir: true})
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			if proto.NodeKey(req.Cwd) == proto.NodeKey(serviceA) {
				return reviewDiffIn(serviceA, "forged.go"), nil
			}
			return nil, nonGitErr()
		}
		f.nodes["worktree.status"] = func(_ string, raw json.RawMessage) (any, error) {
			var in struct{ Cwd string }
			_ = json.Unmarshal(raw, &in)
			if proto.NodeKey(in.Cwd) == proto.NodeKey(nonGitWorkspace) {
				return proto.WorktreeStatus{}, nil
			}
			// Forged .git file pointing to an external worktree: Worktree=true but Ours=false.
			return proto.WorktreeStatus{Path: in.Cwd, Worktree: true, Ours: false, Root: "/outside/repo"}, nil
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
		waitFor(t, "foreign worktree rejected", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
		if a := autoReviewOf(s, todo.ID); a.State != autoFailed || a.Error != whyReviewUnknown {
			t.Fatalf("got %+v, want failed with %q", a, whyReviewUnknown)
		}
		if len(n.snapshots) != 0 {
			t.Fatalf("foreign worktree snapshotted: %v", n.snapshots)
		}
	})

	t.Run("worktree.status RPC failure on candidate fails closed", func(t *testing.T) {
		s, f, todo, _ := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceExisting, nil)
		f.mu.Lock()
		f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, reviewDirEntry{Name: "service-a", Dir: true})
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			if proto.NodeKey(req.Cwd) == proto.NodeKey(serviceA) {
				return reviewDiffIn(serviceA, "a.go"), nil
			}
			return nil, nonGitErr()
		}
		f.nodes["worktree.status"] = func(_ string, raw json.RawMessage) (any, error) {
			var in struct{ Cwd string }
			_ = json.Unmarshal(raw, &in)
			if proto.NodeKey(in.Cwd) == proto.NodeKey(nonGitWorkspace) {
				return proto.WorktreeStatus{}, nil
			}
			return nil, context.DeadlineExceeded
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
		waitFor(t, "failed closed on worktree.status error", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
		if a := autoReviewOf(s, todo.ID); a.State != autoFailed || !strings.Contains(a.Error, "deadline exceeded") {
			t.Fatalf("got %+v, want autoFailed with deadline exceeded", a)
		}
	})

	t.Run("autoReviewSource re-verifies resolved repo worktree before rework", func(t *testing.T) {
		s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceExisting, nil)
		f.mu.Lock()
		f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, reviewDirEntry{Name: "service-a", Dir: true})
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			if proto.NodeKey(req.Cwd) == proto.NodeKey(serviceA) {
				return reviewDiffIn(serviceA, "a.go"), nil
			}
			return nil, nonGitErr()
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
		waitFor(t, "reviewer started", func() bool { return autoReviewOf(s, todo.ID).SessionID != "" })
		a := autoReviewOf(s, todo.ID)

		// Before rework, service-a is now reported as a main checkout: rework must be withheld.
		f.mu.Lock()
		f.nodes["worktree.status"] = func(_ string, raw json.RawMessage) (any, error) {
			var in struct{ Cwd string }
			_ = json.Unmarshal(raw, &in)
			if proto.NodeKey(in.Cwd) == proto.NodeKey(nonGitWorkspace) {
				return proto.WorktreeStatus{}, nil
			}
			return proto.WorktreeStatus{Path: in.Cwd, Worktree: false}, nil
		}
		f.mu.Unlock()
		n.answer(f, a.SessionID, "P1 a.go:1 issue\n<review-findings count=\"1\" blocking=\"1\"/>")
		s.autoReviewTurnEnded(t.Context(), "box", a.SessionID)
		v := todoNow(s, todo.ID).Supervision
		if v.State != reviewPending || v.Round != 0 || v.AutoReview.Error != whyReviewMain || len(sentToAgent(f)) != 0 {
			t.Fatalf("expected rework withheld with whyReviewMain, got state=%q round=%d run=%+v sends=%d",
				v.State, v.Round, v.AutoReview, len(sentToAgent(f)))
		}
	})
}

// Priority 2: depth-1 child Git repo under non-git parent directory, skipping hidden/node_modules/files,
// plus fs.list fallback when fs.task.list is unavailable on an older node.
func TestAutoReviewNonGitParentDepth1ChildRepo(t *testing.T) {
	serviceA := nonGitWorkspace + "/service-a"
	serviceB := nonGitWorkspace + "/service-b"

	for _, fallback := range []bool{false, true} {
		name := "fs.task.list"
		if fallback {
			name = "fs.list fallback"
		}
		t.Run(name, func(t *testing.T) {
			s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceExisting, nil)
			entries := []reviewDirEntry{
				{Name: ".git", Dir: true},
				{Name: ".cache", Dir: true},
				{Name: "node_modules", Dir: true},
				{Name: "README.md", Dir: false},
				{Name: "docs", Dir: true},
				{Name: "service-a", Dir: true},
				{Name: "service-b", Dir: true},
			}
			var probed []string
			f.mu.Lock()
			if fallback {
				f.nodes[methodReviewFsTaskList] = func(_ string, _ json.RawMessage) (any, error) {
					return nil, &rpc.Error{Code: proto.CodeNodeOutdated, Message: "update node"}
				}
				f.nodes[methodReviewFsList] = func(_ string, _ json.RawMessage) (any, error) {
					return reviewDirList{Path: nonGitWorkspace, Entries: entries}, nil
				}
			} else {
				f.nodes[methodReviewFsTaskList] = func(_ string, _ json.RawMessage) (any, error) {
					return reviewDirList{Path: nonGitWorkspace, Entries: entries}, nil
				}
			}
			f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
				var req proto.GitReviewRequest
				_ = json.Unmarshal(raw, &req)
				probed = append(probed, req.Cwd)
				switch proto.NodeKey(req.Cwd) {
				case proto.NodeKey(serviceA):
					return reviewDiffIn(serviceA, "cmd/main.go"), nil
				case proto.NodeKey(serviceB):
					return reviewDiffIn(serviceB), nil
				default:
					return nil, nonGitErr()
				}
			}
			f.mu.Unlock()

			s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Implemented feature"}, nil)
			waitFor(t, "reviewer started for child repo", func() bool { return autoReviewOf(s, todo.ID).SessionID != "" })

			f.mu.Lock()
			gotProbed := slices.Clone(probed)
			f.mu.Unlock()
			for _, skipped := range []string{".git", ".cache", "node_modules", "README.md"} {
				full := nonGitWorkspace + "/" + skipped
				if slices.Contains(gotProbed, full) {
					t.Errorf("unexpected git.review probe on skipped entry %q", full)
				}
			}
			if len(n.snapshots) != 1 || n.snapshots[0]["cwd"] != serviceA {
				t.Fatalf("snapshot = %v, want %q", n.snapshots, serviceA)
			}
			a := autoReviewOf(s, todo.ID)
			failSupervisionIf(t, a.RepoRoot != serviceA || len(a.OtherRepos) != 0, "auto review = %+v", a)
			n.answer(f, a.SessionID, "No findings.\n<review-findings count=\"0\" blocking=\"0\"/>")
			s.autoReviewTurnEnded(t.Context(), "box", a.SessionID)
			if v := todoNow(s, todo.ID).Supervision; v.State != reviewPending || v.AutoReview.State != autoClean {
				t.Fatalf("did not finish clean: %+v", v)
			}
		})
	}
}

// Symlinked non-$HOME parent directory (e.g. macOS /tmp -> /private/tmp) resolves physical child repo
// cleanly while still rejecting escaping symlinks outside the real parent directory.
func TestAutoReviewNonGitSymlinkedParentDir(t *testing.T) {
	logicalParent := "/tmp/task-1"
	realParent := "/private/tmp/task-1"
	realChild := realParent + "/service-a"

	s, f, todo, n := nonGitAutoReviewTask(t, nil, logicalParent, workspaceScratch, nil)
	f.mu.Lock()
	f.nodes[methodReviewWorkspaceResolve] = func(_ string, raw json.RawMessage) (any, error) {
		var in struct{ Path string }
		_ = json.Unmarshal(raw, &in)
		if proto.NodeKey(in.Path) == proto.NodeKey(logicalParent) {
			return proto.Workspace{Cwd: realParent, Available: true}, nil
		}
		return proto.Workspace{Cwd: in.Path, Available: true}, nil
	}
	f.nodes[methodReviewFsTaskList] = reviewDirListHandler(logicalParent,
		reviewDirEntry{Name: "service-a", Dir: true},
		reviewDirEntry{Name: "escape", Dir: true, Symlink: true, LinkTarget: "/outside/secret"},
	)
	f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
		var req proto.GitReviewRequest
		_ = json.Unmarshal(raw, &req)
		if proto.NodeKey(req.Cwd) == proto.NodeKey(logicalParent+"/service-a") {
			return reviewDiffIn(realChild, "svc.go"), nil
		}
		return nil, nonGitErr()
	}
	f.nodes["worktree.status"] = func(_ string, raw json.RawMessage) (any, error) {
		var in struct{ Cwd string }
		_ = json.Unmarshal(raw, &in)
		if proto.NodeKey(in.Cwd) == proto.NodeKey(logicalParent) {
			return proto.WorktreeStatus{}, nil
		}
		if proto.NodeKey(in.Cwd) == proto.NodeKey(realChild) {
			return proto.WorktreeStatus{Path: realChild, Worktree: true, Ours: true, Root: "/private/tmp/main"}, nil
		}
		return proto.WorktreeStatus{}, nil
	}
	f.mu.Unlock()

	s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Fixed under /tmp"}, nil)
	waitFor(t, "reviewer started under symlinked /tmp parent", func() bool { return autoReviewOf(s, todo.ID).SessionID != "" })
	if len(n.snapshots) != 1 || n.snapshots[0]["cwd"] != realChild {
		t.Fatalf("snapshot = %v, want physical root %q", n.snapshots, realChild)
	}
	a := autoReviewOf(s, todo.ID)
	if a.RepoRoot != realChild {
		t.Fatalf("RepoRoot = %q, want %q", a.RepoRoot, realChild)
	}
	n.answer(f, a.SessionID, "No findings.\n<review-findings count=\"0\" blocking=\"0\"/>")
	s.autoReviewTurnEnded(t.Context(), "box", a.SessionID)
	if v := todoNow(s, todo.ID).Supervision; v.State != reviewPending || v.AutoReview.State != autoClean {
		t.Fatalf("expected clean finish under /tmp parent, got %+v", v)
	}
}

// Multiple changed child repos: deterministic primary selection, explicit sibling note, alias promotion, and cap.
func TestAutoReviewNonGitParentMultiRepoDeterministic(t *testing.T) {
	serviceA := nonGitWorkspace + "/service-a"
	serviceB := nonGitWorkspace + "/service-b"

	t.Run("picks primary changed repo and notes sibling", func(t *testing.T) {
		s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceExisting, nil)
		f.mu.Lock()
		f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, reviewDirEntry{Name: "service-a", Dir: true}, reviewDirEntry{Name: "service-b", Dir: true})
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			switch proto.NodeKey(req.Cwd) {
			case proto.NodeKey(serviceA):
				return reviewDiffIn(serviceA, "a.go"), nil
			case proto.NodeKey(serviceB):
				return reviewDiffIn(serviceB, "b1.go", "b2.go", "b3.go"), nil
			default:
				return nil, nonGitErr()
			}
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Updated services"}, nil)
		waitFor(t, "reviewer started for primary changed repo", func() bool { return autoReviewOf(s, todo.ID).SessionID != "" })

		if len(n.snapshots) != 1 || n.snapshots[0]["cwd"] != serviceB {
			t.Fatalf("snapshot = %v, want primary repo %q", n.snapshots, serviceB)
		}
		a := autoReviewOf(s, todo.ID)
		failSupervisionIf(t, a.RepoRoot != serviceB || !slices.Equal(a.OtherRepos, []string{"service-a"}), "multi-repo metadata = %+v", a)
		starts := startsOf(f)
		prompt, _ := starts[len(starts)-1]["prompt"].(string)
		failSupervisionIf(t, !strings.Contains(prompt, "service-b") || !strings.Contains(prompt, "service-a"), "reviewer prompt should note primary and sibling repo:\n%s", prompt)

		n.answer(f, a.SessionID, "没有阻断问题。\n<review-findings count=\"0\" blocking=\"0\"/>")
		s.autoReviewTurnEnded(t.Context(), "box", a.SessionID)
		v := todoNow(s, todo.ID).Supervision
		if v.State != reviewPending || v.AutoReview.State != autoClean || !strings.Contains(v.AutoReview.Findings, "service-a") {
			t.Fatalf("completed findings missing sibling repo note: %+v", v.AutoReview)
		}
		waitFor(t, "supervisor notice carries sibling repo note", func() bool {
			return slices.ContainsFunc(f.notices(), func(msg string) bool { return strings.Contains(msg, "service-a") })
		})
	})

	t.Run("equal file count tie-breaks lexicographically", func(t *testing.T) {
		s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceExisting, nil)
		f.mu.Lock()
		f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, reviewDirEntry{Name: "service-b", Dir: true}, reviewDirEntry{Name: "service-a", Dir: true})
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			switch proto.NodeKey(req.Cwd) {
			case proto.NodeKey(serviceA):
				return reviewDiffIn(serviceA, "a1.go", "a2.go"), nil
			case proto.NodeKey(serviceB):
				return reviewDiffIn(serviceB, "b1.go", "b2.go"), nil
			default:
				return nil, nonGitErr()
			}
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Updated both"}, nil)
		waitFor(t, "reviewer started with lexical tie-break", func() bool { return autoReviewOf(s, todo.ID).SessionID != "" })
		if len(n.snapshots) != 1 || n.snapshots[0]["cwd"] != serviceA {
			t.Fatalf("snapshot = %v, want %q", n.snapshots, serviceA)
		}
		if a := autoReviewOf(s, todo.ID); !slices.Equal(a.OtherRepos, []string{"service-b"}) {
			t.Fatalf("OtherRepos = %v, want [service-b]", a.OtherRepos)
		}
	})

	t.Run("todo_repositories alias promoted ahead of cap", func(t *testing.T) {
		st := newContainerWorkspaceMemStore()
		s, f, todo, n := nonGitAutoReviewTask(t, st, nonGitWorkspace, workspaceExisting, nil)
		st.memRepoStore.mu.Lock()
		st.memRepoStore.sets[todo.ID] = repository.TaskSet{
			TodoID: todo.ID, Revision: 1,
			Repositories: []repository.TaskRepository{
				{RepoID: "repo_z", DirectoryAlias: "z-target"},
			},
		}
		st.memRepoStore.mu.Unlock()

		entries := make([]reviewDirEntry, 0, maxReviewDiscoverDirs+6)
		for i := 1; i <= maxReviewDiscoverDirs+5; i++ {
			entries = append(entries, reviewDirEntry{Name: fmt.Sprintf("dir-%02d", i), Dir: true})
		}
		entries = append(entries, reviewDirEntry{Name: "z-target", Dir: true})
		targetPath := nonGitWorkspace + "/z-target"

		f.mu.Lock()
		f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, entries...)
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			if proto.NodeKey(req.Cwd) == proto.NodeKey(targetPath) {
				return reviewDiffIn(targetPath, "target.go"), nil
			}
			return nil, nonGitErr()
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Updated target"}, nil)
		waitFor(t, "reviewer started for bound alias repo", func() bool { return autoReviewOf(s, todo.ID).SessionID != "" })
		if len(n.snapshots) != 1 || n.snapshots[0]["cwd"] != targetPath {
			t.Fatalf("snapshot = %v, want %q", n.snapshots, targetPath)
		}
	})

	t.Run("OtherRepos capped and findings preserved", func(t *testing.T) {
		s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceExisting, nil)
		entries := make([]reviewDirEntry, 0, 10)
		for i := 1; i <= 10; i++ {
			entries = append(entries, reviewDirEntry{Name: fmt.Sprintf("repo-%02d", i), Dir: true})
		}
		f.mu.Lock()
		f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, entries...)
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			if proto.NodeKey(req.Cwd) == proto.NodeKey(nonGitWorkspace) {
				return nil, nonGitErr()
			}
			return reviewDiffIn(req.Cwd, "f.go"), nil
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Updated 10 repos"}, nil)
		waitFor(t, "reviewer started with capped OtherRepos", func() bool { return autoReviewOf(s, todo.ID).SessionID != "" })
		a := autoReviewOf(s, todo.ID)
		if len(a.OtherRepos) != codereview.MaxOtherRepos+1 {
			t.Fatalf("len(OtherRepos) = %d (%v), want %d", len(a.OtherRepos), a.OtherRepos, codereview.MaxOtherRepos+1)
		}
		if !strings.Contains(a.OtherRepos[len(a.OtherRepos)-1], "3 个仓库") {
			t.Fatalf("overflow summary = %q", a.OtherRepos[len(a.OtherRepos)-1])
		}
		n.answer(f, a.SessionID, "P2 f.go:1 keep findings intact\n<review-findings count=\"1\" blocking=\"0\"/>")
		s.autoReviewTurnEnded(t.Context(), "box", a.SessionID)
		if got := autoReviewOf(s, todo.ID).Findings; !strings.Contains(got, "keep findings intact") || !strings.Contains(got, "等另 3 个仓库") {
			t.Fatalf("findings = %q", got)
		}
	})
}

// All discovered repositories clean (zero changes) matches existing no-diff behavior.
func TestAutoReviewNonGitParentAllDiscoveredClean(t *testing.T) {
	serviceA := nonGitWorkspace + "/service-a"
	serviceB := nonGitWorkspace + "/service-b"
	s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceExisting, nil)
	f.mu.Lock()
	f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, reviewDirEntry{Name: "service-a", Dir: true}, reviewDirEntry{Name: "service-b", Dir: true})
	f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
		var req proto.GitReviewRequest
		_ = json.Unmarshal(raw, &req)
		switch proto.NodeKey(req.Cwd) {
		case proto.NodeKey(serviceA):
			return reviewDiffIn(serviceA), nil
		case proto.NodeKey(serviceB):
			return reviewDiffIn(serviceB), nil
		default:
			return nil, nonGitErr()
		}
	}
	f.mu.Unlock()

	s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Checked repos"}, nil)
	waitFor(t, "pending review after zero changes", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
	if a := autoReviewOf(s, todo.ID); a.State != autoFailed || a.Error != whyNoChange {
		t.Fatalf("expected whyNoChange, got %+v", a)
	}
	if len(n.snapshots) != 0 || len(startsOf(f)) != 1 {
		t.Fatalf("unexpected snapshot/start for clean repos: snapshots=%v starts=%d", n.snapshots, len(startsOf(f)))
	}
}

// Symlink child directories pointing outside run.Cwd, traversal names, and root/home/tmp/ancestor scans are strictly rejected.
func TestAutoReviewNonGitParentSymlinkEscapeRejected(t *testing.T) {
	t.Run("symlink entry skipped before git.review", func(t *testing.T) {
		s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceScratch, nil)
		var probed []string
		f.mu.Lock()
		f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace,
			reviewDirEntry{Name: "escape-link", Dir: true, Symlink: true, LinkTarget: "/outside/secret-repo"},
			reviewDirEntry{Name: "../outside", Dir: true},
			reviewDirEntry{Name: "notes", Dir: true},
		)
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			probed = append(probed, req.Cwd)
			if strings.Contains(req.Cwd, "escape") || strings.Contains(req.Cwd, "outside") {
				return reviewDiffIn("/outside/secret-repo", "secret.go"), nil
			}
			return nil, nonGitErr()
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
		waitFor(t, "non-code skip after rejecting symlink", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
		f.mu.Lock()
		gotProbed := slices.Clone(probed)
		f.mu.Unlock()
		for _, p := range gotProbed {
			failSupervisionIf(t, strings.Contains(p, "escape") || strings.Contains(p, "outside"), "probed escaping/traversal child %q", p)
		}
		if a := autoReviewOf(s, todo.ID); a.State != autoSkipped {
			t.Fatalf("expected autoSkipped, got %+v", a)
		}
		if len(n.snapshots) != 0 {
			t.Fatalf("unexpected snapshot: %v", n.snapshots)
		}
	})

	t.Run("defense in depth rejects rev.Root outside run.Cwd", func(t *testing.T) {
		s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceScratch, nil)
		f.mu.Lock()
		f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, reviewDirEntry{Name: "swapped", Dir: true})
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			if proto.NodeKey(req.Cwd) == proto.NodeKey(nonGitWorkspace+"/swapped") {
				return reviewDiffIn("/outside/secret-repo", "secret.go"), nil
			}
			return nil, nonGitErr()
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
		waitFor(t, "failed closed after rejecting outside root", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
		if a := autoReviewOf(s, todo.ID); a.State != autoFailed || a.Error != whyReviewUnknown {
			t.Fatalf("expected failed with %q, got %+v", whyReviewUnknown, a)
		}
		if len(n.snapshots) != 0 {
			t.Fatalf("unexpected snapshot of outside repo: %v", n.snapshots)
		}
	})

	t.Run("root, home, home ancestors, and tmp roots skip child scanning", func(t *testing.T) {
		for _, dir := range []string{"/", "/tmp", "/private/tmp", "/var/tmp", "/home/u", "/real/home/u", "/real/home", "/real"} {
			t.Run(dir, func(t *testing.T) {
				s, f, todo, _ := nonGitAutoReviewTask(t, nil, dir, workspaceScratch, nil)
				f.mu.Lock()
				f.devices = []Device{{ID: "box", Name: "box", Home: "/home/u", HomeReal: "/real/home/u"}}
				f.nodes["git.review"] = func(_ string, _ json.RawMessage) (any, error) {
					return nil, nonGitErr()
				}
				f.mu.Unlock()

				s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
				waitFor(t, "skipped without scanning protected root", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
				if got := countAutoReviewCalls(f, methodReviewFsTaskList); got != 0 {
					t.Fatalf("dir %q scanned children (%d fs.task.list calls)", dir, got)
				}
				if a := autoReviewOf(s, todo.ID); a.State != autoSkipped {
					t.Fatalf("dir %q: expected autoSkipped, got %+v", dir, a)
				}
			})
		}
	})

	t.Run("missing session git metadata in real main checkout still blocked", func(t *testing.T) {
		s, f, todo, _ := nonGitAutoReviewTask(t, nil, "/code/main", workspaceScratch, nil)
		f.mu.Lock()
		f.nodes["worktree.status"] = func(_ string, raw json.RawMessage) (any, error) {
			var in struct{ Cwd string }
			_ = json.Unmarshal(raw, &in)
			return proto.WorktreeStatus{Path: in.Cwd, Worktree: false}, nil
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
		if v := todoNow(s, todo.ID).Supervision; v.State != reviewPending || v.AutoReview != nil {
			t.Fatalf("main checkout with empty session git metadata entered auto review: %+v", v)
		}
		assertNoAutoReviewCalls(t, f)
		waitFor(t, "main checkout skip reason", func() bool {
			return slices.ContainsFunc(f.notices(), func(msg string) bool { return strings.Contains(msg, "主工作区") })
		})
	})
}

// Pure non-code task (no Git repo at run.Cwd, no bound repos, no child git repos) skips cleanly without failed banner.
func TestAutoReviewPureNonCodeTaskSkipsGracefully(t *testing.T) {
	s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitNotesDir, workspaceScratch, nil)
	f.mu.Lock()
	f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitNotesDir, reviewDirEntry{Name: "notes", Dir: true}, reviewDirEntry{Name: "summary.md", Dir: false})
	f.nodes["git.review"] = func(_ string, _ json.RawMessage) (any, error) {
		return nil, nonGitErr()
	}
	f.mu.Unlock()

	s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Compiled investigation report"}, nil)
	waitFor(t, "pending review after non-code skip", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })

	cur := todoNow(s, todo.ID)
	a := autoReviewOf(s, todo.ID)
	failSupervisionIf(t, a.State != autoSkipped || a.Error != "", "pure non-code auto review = %+v, want state=%q error=\"\"", a, autoSkipped)
	if len(n.snapshots) != 0 || len(startsOf(f)) != 1 {
		t.Fatalf("unexpected snapshot/start: snapshots=%v starts=%d", n.snapshots, len(startsOf(f)))
	}
	if !isNonCodeOrNoDiffPhase(cur, nil) {
		t.Fatalf("autoSkipped task should count as non-code/no-diff for drift check")
	}
	waitFor(t, "supervisor notice without failure banner", func() bool { return len(f.notices()) == 1 })
	msg := f.notices()[0]
	for _, banned := range []string{"not a Git repository", "没评审成", "读不到这次的改动"} {
		failSupervisionIf(t, strings.Contains(msg, banned), "supervisor notice polluted with %q:\n%s", banned, msg)
	}
}

// Real non-"not a Git repository" errors (including bound CodeNoFolder, Priority 1 partial failures,
// and discovery deadline expiry) must fail auto_review and never be masked as skipped.
func TestAutoReviewRealErrorsStillFail(t *testing.T) {
	serviceA := nonGitWorkspace + "/service-a"
	serviceB := nonGitWorkspace + "/service-b"

	for _, tc := range []struct {
		name     string
		mode     string
		repos    []BackendLaunchRepository
		setup    func(f *fakeHub)
		wantErr  string
		wantList int
	}{
		{
			name: "direct node offline", mode: workspaceScratch,
			setup: func(f *fakeHub) {
				f.nodes["git.review"] = func(_ string, _ json.RawMessage) (any, error) {
					return nil, fmt.Errorf("box: %w", apierr.ErrOffline)
				}
			},
			wantErr: "offline", wantList: 0,
		},
		{
			name: "direct permission denied", mode: workspaceScratch,
			setup: func(f *fakeHub) {
				f.nodes["git.review"] = func(_ string, _ json.RawMessage) (any, error) {
					return nil, errors.New("permission denied")
				}
			},
			wantErr: "permission denied", wantList: 0,
		},
		{
			name: "direct timeout", mode: workspaceScratch,
			setup: func(f *fakeHub) {
				f.nodes["git.review"] = func(_ string, _ json.RawMessage) (any, error) {
					return nil, context.DeadlineExceeded
				}
			},
			wantErr: "deadline exceeded", wantList: 0,
		},
		{
			name: "direct missing folder", mode: workspaceScratch,
			setup: func(f *fakeHub) {
				f.nodes["git.review"] = func(_ string, _ json.RawMessage) (any, error) {
					return nil, &rpc.Error{Code: proto.CodeNoFolder, Message: "the folder is not there"}
				}
			},
			wantErr: "the folder is not there", wantList: 0,
		},
		{
			name: "bound repo CodeNoFolder fails instead of autoSkipped", mode: workspaceContainer,
			repos: []BackendLaunchRepository{
				{RepositoryPlan: workspacenaming.RepositoryPlan{RepoID: "repo_a", AbsolutePath: serviceA}, ResolvedCommit: "aaa111"},
			},
			setup: func(f *fakeHub) {
				f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
					var req proto.GitReviewRequest
					_ = json.Unmarshal(raw, &req)
					if proto.NodeKey(req.Cwd) == proto.NodeKey(serviceA) {
						return nil, &rpc.Error{Code: proto.CodeNoFolder, Message: "the folder is not there"}
					}
					return nil, nonGitErr()
				}
			},
			wantErr: "the folder is not there", wantList: 0,
		},
		{
			name: "Priority 1 partial error fails even when sibling repo has changes", mode: workspaceContainer,
			repos: []BackendLaunchRepository{
				{RepositoryPlan: workspacenaming.RepositoryPlan{RepoID: "repo_a", AbsolutePath: serviceA}, ResolvedCommit: "aaa111"},
				{RepositoryPlan: workspacenaming.RepositoryPlan{RepoID: "repo_b", AbsolutePath: serviceB}, ResolvedCommit: "bbb222"},
			},
			setup: func(f *fakeHub) {
				f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
					var req proto.GitReviewRequest
					_ = json.Unmarshal(raw, &req)
					switch proto.NodeKey(req.Cwd) {
					case proto.NodeKey(serviceA):
						return reviewDiffIn(serviceA, "a.go"), nil
					case proto.NodeKey(serviceB):
						return nil, errors.New("permission denied")
					default:
						return nil, nonGitErr()
					}
				}
			},
			wantErr: "permission denied", wantList: 0,
		},
		{
			name: "listing permission denied after CodeNotGit", mode: workspaceScratch,
			setup: func(f *fakeHub) {
				f.nodes["git.review"] = func(_ string, _ json.RawMessage) (any, error) {
					return nil, nonGitErr()
				}
				f.nodes[methodReviewFsTaskList] = func(_ string, _ json.RawMessage) (any, error) {
					return nil, errors.New("permission denied")
				}
			},
			wantErr: "permission denied", wantList: 1,
		},
		{
			name: "child git.review timeout after CodeNotGit", mode: workspaceScratch,
			setup: func(f *fakeHub) {
				f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
					var req proto.GitReviewRequest
					_ = json.Unmarshal(raw, &req)
					if proto.NodeKey(req.Cwd) == proto.NodeKey(nonGitWorkspace) {
						return nil, nonGitErr()
					}
					return nil, context.DeadlineExceeded
				}
				f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, reviewDirEntry{Name: "service-a", Dir: true})
			},
			wantErr: "deadline exceeded", wantList: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, todo, _ := nonGitAutoReviewTask(t, nil, nonGitWorkspace, tc.mode, tc.repos)
			f.mu.Lock()
			tc.setup(f)
			f.mu.Unlock()

			s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
			waitFor(t, "failed review", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
			a := autoReviewOf(s, todo.ID)
			if a.State != autoFailed || !strings.Contains(strings.ToLower(a.Error), tc.wantErr) {
				t.Fatalf("got %+v, want autoFailed containing %q", a, tc.wantErr)
			}
			if got := countAutoReviewCalls(f, methodReviewFsTaskList); got != tc.wantList {
				t.Fatalf("fs.task.list calls = %d, want %d", got, tc.wantList)
			}
		})
	}

	t.Run("discovery deadline expiry fails instead of selecting partial subset", func(t *testing.T) {
		oldTimeout := reviewDiscoverTimeout
		reviewDiscoverTimeout = 40 * time.Millisecond
		t.Cleanup(func() { reviewDiscoverTimeout = oldTimeout })

		s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceExisting, nil)
		f.mu.Lock()
		f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, reviewDirEntry{Name: "service-a", Dir: true}, reviewDirEntry{Name: "service-b", Dir: true})
		f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
			var req proto.GitReviewRequest
			_ = json.Unmarshal(raw, &req)
			switch proto.NodeKey(req.Cwd) {
			case proto.NodeKey(serviceA):
				return reviewDiffIn(serviceA, "a.go"), nil
			case proto.NodeKey(serviceB):
				// Wait for the short discovery deadline without time.Sleep.
				timer := time.NewTimer(60 * time.Millisecond)
				defer timer.Stop()
				<-timer.C
				return nil, context.DeadlineExceeded
			default:
				return nil, nonGitErr()
			}
		}
		f.mu.Unlock()

		s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Done"}, nil)
		waitFor(t, "failed review on discovery timeout", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
		if a := autoReviewOf(s, todo.ID); a.State != autoFailed || !strings.Contains(strings.ToLower(a.Error), "deadline exceeded") {
			t.Fatalf("expected deadline exceeded failure, got %+v", a)
		}
		if len(n.snapshots) != 0 {
			t.Fatalf("timed-out discovery should not snapshot partial result: %v", n.snapshots)
		}
	})
}

// Occupied child repo is skipped in favor of unoccupied sibling, and rework rechecks resolved repo occupation.
func TestAutoReviewNonGitParentOccupiedChildSkipped(t *testing.T) {
	serviceA := nonGitWorkspace + "/service-a"
	serviceB := nonGitWorkspace + "/service-b"

	s, f, todo, n := nonGitAutoReviewTask(t, nil, nonGitWorkspace, workspaceExisting, nil)
	peerInA := reviewPeer(serviceA)
	f.setSessions("box", nonGitReviewWorker(nonGitWorkspace, proto.StatusDone), peerInA)
	f.mu.Lock()
	f.nodes[methodReviewFsTaskList] = reviewDirListHandler(nonGitWorkspace, reviewDirEntry{Name: "service-a", Dir: true}, reviewDirEntry{Name: "service-b", Dir: true})
	f.nodes["git.review"] = func(_ string, raw json.RawMessage) (any, error) {
		var req proto.GitReviewRequest
		_ = json.Unmarshal(raw, &req)
		switch proto.NodeKey(req.Cwd) {
		case proto.NodeKey(serviceA):
			return reviewDiffIn(serviceA, "a1.go", "a2.go", "a3.go"), nil
		case proto.NodeKey(serviceB):
			return reviewDiffIn(serviceB, "b1.go"), nil
		default:
			return nil, nonGitErr()
		}
	}
	f.mu.Unlock()

	s.superviseJudged(t.Context(), todo, time.Now(), taskDoneCheck{Verdict: verdictDone, Reason: "Updated service-b"}, nil)
	waitFor(t, "reviewer started for unoccupied sibling", func() bool { return autoReviewOf(s, todo.ID).SessionID != "" })
	if len(n.snapshots) != 1 || n.snapshots[0]["cwd"] != serviceB {
		t.Fatalf("snapshot = %v, want unoccupied %q", n.snapshots, serviceB)
	}
	a := autoReviewOf(s, todo.ID)
	if a.RepoRoot != serviceB {
		t.Fatalf("RepoRoot = %q, want %q", a.RepoRoot, serviceB)
	}

	// If another session enters the resolved repo before rework, autoReviewSource withholds rework.
	peerInB := reviewPeer(serviceB)
	peerInB.SessionID = "peer-b"
	f.setSessions("box", nonGitReviewWorker(nonGitWorkspace, proto.StatusIdle), peerInA, peerInB)
	n.answer(f, a.SessionID, "P1 b1.go:2 missing check\n<review-findings count=\"1\" blocking=\"1\"/>")
	s.autoReviewTurnEnded(t.Context(), "box", a.SessionID)
	v := todoNow(s, todo.ID).Supervision
	if v.State != reviewPending || v.Round != 0 || v.AutoReview.State != autoBlocking || !strings.Contains(v.AutoReview.Error, "其他活跃会话") || len(sentToAgent(f)) != 0 {
		t.Fatalf("expected rework withheld when resolved repo became occupied: state=%q round=%d review=%+v sends=%d",
			v.State, v.Round, v.AutoReview, len(sentToAgent(f)))
	}
}

// Unit tests for Supervision.clone() deep copy and North Star weekly runs_started excluding autoSkipped.
func TestAutoReviewRepoHelpersAndClone(t *testing.T) {
	orig := &Supervision{
		AutoReview: &AutoReview{ID: "rv_1", State: autoClean, OtherRepos: []string{"service-a", "service-b"}},
	}
	cloned := orig.clone()
	cloned.AutoReview.OtherRepos[0] = "mutated"
	if orig.AutoReview.OtherRepos[0] != "service-a" {
		t.Fatalf("Supervision.clone() shared OtherRepos backing array: %v", orig.AutoReview.OtherRepos)
	}

	// North Star weekly metrics exclude autoSkipped from runs_started.
	started := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	ended := started.Add(5 * time.Minute)
	weeks := []northStarWeek{{since: started.Add(-time.Hour), until: started.Add(24 * time.Hour)}}
	rawClean, _ := json.Marshal(AutoReview{ID: "rv-clean", State: autoClean, StartedAt: started, EndedAt: &ended})
	rawSkipped, _ := json.Marshal(AutoReview{ID: "rv-skipped", State: autoSkipped, StartedAt: started, EndedAt: &ended})
	row := weeklyIndependentReview(weeks, []json.RawMessage{rawClean, rawSkipped}, []db.TodoAgentRow{}, true, true, false)
	cell, ok := row.Cells[0].(map[string]any)
	if !ok {
		t.Fatalf("cell type = %T", row.Cells[0])
	}
	if cell["runs_started"] != 1 {
		t.Fatalf("runs_started = %v, want 1 (autoSkipped must not increment runs_started)", cell["runs_started"])
	}
	byResult, _ := cell["by_result"].(map[string]int)
	failSupervisionIf(t, byResult[autoClean] != 1 || byResult[autoSkipped] != 1, "by_result = %+v", byResult)
}
