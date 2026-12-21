package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	repository "github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
)

func (e *Executor) materialize(ctx context.Context, r *taskworkspace.Instance) string {
	if !e.owned(e.journal.Plan.RootPath) || !e.sameGitDir(r) {
		return "identity_mismatch"
	}
	// A completed command whose receipt was lost is adopted through its
	// exact linked-worktree registration.
	if r.State == "materializing" {
		_ = e.clearBareWorktreeConfig(ctx, r)
		if e.checkRegistration(ctx, r) == "" {
			id, err := FileID(r.Path)
			if err != nil {
				return "identity_mismatch"
			}
			e.journal.Identities[r.Path] = id
			r.State = "ready"
			return e.inspect(ctx, r)
		}
	}
	if r.Path != e.journal.Plan.RootPath {
		if _, err := os.Lstat(r.Path); !errors.Is(err, os.ErrNotExist) {
			return "path_conflict"
		}
	}
	args := []string{"worktree", "add", "-b", r.TaskBranch, "--", r.Path, r.ResolvedCommit}
	if local := r.Input.Local; local != nil && local.ExistingBranch {
		tip, err := managedworkspace.RefTip(ctx, r.CommonDir, "refs/heads/"+r.TaskBranch)
		if err != nil || tip != r.ResolvedCommit {
			return "branch_conflict"
		}
		args = []string{"worktree", "add", "--", r.Path, r.TaskBranch}
	} else if tip, err := managedworkspace.RefTip(ctx, r.CommonDir, "refs/heads/"+r.TaskBranch); err != nil {
		return "inspection_failed"
	} else if tip != "" {
		// A branch ref left by a failed `worktree add -b` is safe to resume: Git creates the branch
		// before the checkout can fail or time out (#26906). For remote/private stores keep the
		// historical LegacyPrivate provenance gate; a local repository shares the user's own CommonDir
		// and is admitted on the same three proofs below: the persisted attempt is still materializing,
		// the orphan tip is exactly the frozen resolved commit, and no worktree has the branch checked
		// out. The pre-existing explicit-existing-branch path above handles plans that named a real branch.
		if (r.Input.Local == nil && r.WorkspaceOrigin() != repository.WorkspaceOriginLegacyPrivate) ||
			r.State != "materializing" || tip != r.ResolvedCommit {
			return "branch_conflict"
		}
		fields, err := managedworkspace.WorktreeList(ctx, r.CommonDir)
		if err != nil || slices.Contains(fields, "branch refs/heads/"+r.TaskBranch) {
			return "branch_conflict"
		}
		// Git may create the branch before checkout fails. Resume that exact
		// unmodified branch only after proving no worktree has it checked out.
		args = []string{"worktree", "add", "--", r.Path, r.TaskBranch}
	}
	if r.Input.Local != nil {
		// Local remotes and their helpers are outside the workspace trust boundary.
		// Check only this snapshot offline before Git can leave a new branch behind.
		// Quiet suppresses the object list, which can exceed the command output limit.
		if _, err := e.git(ctx, r.CommonDir, "rev-list", "--objects", "--no-walk", "--quiet", "--missing=error", r.ResolvedCommit, "--"); err != nil {
			return e.checkoutFailure(r, "inspection_failed")
		}
	}
	r.State = "materializing"
	if err := e.save(); err != nil {
		return "persistence_failed"
	}
	if _, err := e.git(ctx, r.CommonDir, args...); err != nil {
		return e.checkoutFailure(r, "worktree_failed")
	}
	id, err := FileID(r.Path)
	if err != nil {
		return "identity_mismatch"
	}
	e.journal.Identities[r.Path] = id
	WorkspaceWorktreeAdded(r)
	if code := e.verifyAddedWorktree(ctx, r); code != "" {
		// Nobody has used this checkout yet. Leaving it behind would make every
		// retry and every corrected plan for this to-do fail on it.
		e.discardUnusedWorktree(ctx, r)
		return code
	}
	// The local files a task needs that Git does not hold (.env), from the main checkout of a computer's own
	// repository; a mirror has none (worktree_include.go). Never a reason for the workspace to fail.
	if e.n != nil && r.Input.Local != nil {
		if src := WorktreeMainCheckout(ctx, r.CommonDir); src != "" {
			e.n.CopyLocalFiles(ctx, src, r.Path)
		}
	}
	r.State = "ready"
	if err = e.save(); err != nil {
		return "persistence_failed"
	}
	return e.inspect(ctx, r)
}

// An object can also disappear between the preflight and checkout.
func (e *Executor) checkoutFailure(r *taskworkspace.Instance, fallback string) string {
	if r.Input.Local != nil && managedworkspace.MissingObjectDiagnostic(e.journal.LastGitStderrSummary) != "" {
		return "local_objects_missing"
	}
	return fallback
}

// WorkspaceWorktreeAdded runs between `git worktree add` and its verification;
// tests use it to make the verification fail.
var WorkspaceWorktreeAdded = func(*taskworkspace.Instance) {}

func (e *Executor) verifyAddedWorktree(ctx context.Context, r *taskworkspace.Instance) string {
	if code := e.clearBareWorktreeConfig(ctx, r); code != "" {
		return code
	}
	if code := e.checkRegistration(ctx, r); code != "" {
		return code
	}
	head, err := managedworkspace.ReadGit(ctx, r.Path, "rev-parse", "HEAD")
	if err != nil || head != r.ResolvedCommit {
		return "git_layout_mismatch"
	}
	return ""
}

// discardUnusedWorktree removes a checkout this receipt created and nobody has
// used: no commit on its task branch and nothing changed in it. It removes the
// task branch only when Persona created it and it still points at the base
// commit, and keeps both when anything is uncertain. A removed instance goes
// back to source_ready, so a retry creates it again. It reports whether the
// instance is gone.
func (e *Executor) discardUnusedWorktree(ctx context.Context, r *taskworkspace.Instance) bool {
	if r.ResolvedCommit == "" || !e.sameGitDir(r) || !e.owned(r.Path) || managedworkspace.NoLinks(r.Path) != nil {
		return false
	}
	if head, err := managedworkspace.ReadGit(ctx, r.Path, "rev-parse", "--verify", "HEAD^{commit}"); err != nil || head != r.ResolvedCommit {
		return false
	}
	if status, err := managedworkspace.ReadGit(ctx, r.Path, "status", "--porcelain", "--untracked-files=all"); err != nil || status != "" {
		return false
	}
	ref := "refs/heads/" + r.TaskBranch
	if tip, err := managedworkspace.RefTip(ctx, r.CommonDir, ref); err != nil || tip != "" && tip != r.ResolvedCommit {
		return false
	}
	if !managedworkspace.RemoveCheckout(ctx, r.CommonDir, r.Path, true, e.git) {
		return false
	}
	delete(e.journal.Identities, r.Path)
	if canDeleteTaskBranch(r) {
		_ = managedworkspace.DeleteTaskBranch(ctx, r.CommonDir, r.TaskBranch, r.ResolvedCommit, false, e.git)
	}
	r.State = "source_ready"
	r.CurrentHead, r.CurrentBranch, r.Dirty = "", "", false
	_ = e.save()
	return true
}

// When a local bare repository enables extensions.worktreeConfig while keeping
// core.bare=true in its shared config, `git -C <bare> worktree add` creates a
// linked worktree without a config.worktree override, so Git treats the new
// checkout itself as bare and refuses working-tree commands (--show-toplevel,
// status, commit). Set core.bare=false only in this worktree's config.worktree
// after verifying registration under r.CommonDir without symlinks.
func (e *Executor) clearBareWorktreeConfig(ctx context.Context, r *taskworkspace.Instance) string {
	if r.Input.Local == nil || !e.sameGitDir(r) || !e.owned(r.Path) {
		return ""
	}
	if managedworkspace.NoLinks(r.Path) != nil || managedworkspace.NoLinks(filepath.Join(r.Path, ".git")) != nil {
		return "git_layout_mismatch"
	}
	bare, err := managedworkspace.ReadGit(ctx, r.Path, "rev-parse", "--is-bare-repository")
	if err != nil || bare != "true" {
		return ""
	}
	wtConfig, err := managedworkspace.ReadGit(ctx, r.CommonDir, "config", "--bool", "--get", "extensions.worktreeConfig")
	if err != nil || wtConfig != "true" {
		return ""
	}
	if code := managedworkspace.CheckWorktreeGitDir(ctx, r.Path, r.CommonDir); code != "" {
		return code
	}

	registered, err := managedworkspace.WorktreeList(ctx, r.CommonDir)
	if err != nil || !managedworkspace.Listed(registered, r.Path) {
		return "git_layout_mismatch"
	}
	if _, err := e.git(ctx, r.Path, "config", "--worktree", "core.bare", "false"); err != nil {
		return "git_layout_mismatch"
	}
	return ""
}
func (e *Executor) checkRegistration(ctx context.Context, r *taskworkspace.Instance) string {
	if managedworkspace.NoLinks(r.Path) != nil || !e.sameGitDir(r) || r.Input.Local != nil && !e.owned(r.Path) {
		return "identity_mismatch"
	}
	return managedworkspace.CheckRegistration(ctx, r.Path, r.CommonDir, r.Input.Local == nil)
}

func (e *Executor) inspect(ctx context.Context, r *taskworkspace.Instance) string {
	if code := e.inspectCheckout(ctx, r); code != "" {
		return code
	}
	status, err := managedworkspace.ReadGit(ctx, r.Path, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return "inspection_failed"
	}
	r.Dirty = status != ""
	r.Error = nil
	return ""
}

func (e *Executor) inspectCheckout(ctx context.Context, r *taskworkspace.Instance) string {
	if code := e.ownershipProblem(e.journal.Plan.RootPath); code != "" {
		return code
	}
	if code := e.ownershipProblem(r.Path); code != "" {
		return code
	}
	if code := e.checkRegistration(ctx, r); code != "" {
		return code
	}
	branch, err := managedworkspace.ReadGit(ctx, r.Path, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || branch != r.TaskBranch && !e.featureBranch(ctx, r, branch) {
		return "workspace_drift"
	}
	head, err := managedworkspace.ReadGit(ctx, r.Path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "workspace_drift"
	}
	r.CurrentHead, r.CurrentBranch = head, branch
	return ""
}

// featureBranch reports whether branch, checked out in the registered task
// worktree r instead of its task branch, is still task work. Agents follow
// repository rules and switch to a branch of their own inside the worktree
// (`git switch -c feat/...`); the checkout, its registration and its commits
// are intact, so resume, launch and cleanup keep working on it. Being back on
// the base the task was prepared from, on the repository's default branch, or
// on a branch that has no local ref means the checkout no longer holds the
// task's work, which stays workspace_drift. Cleanup only ever deletes the task
// branch, never this one.
func (e *Executor) featureBranch(ctx context.Context, r *taskworkspace.Instance, branch string) bool {
	if branch == "" || branch == "HEAD" {
		return false
	}
	protected := []string{"main", "master"}
	if name, ok := strings.CutPrefix(r.ResolvedRef, "refs/heads/"); ok {
		protected = append(protected, name)
	}
	if ref := r.Input.RequestedRef; ref.Kind == "branch" {
		protected = append(protected, strings.TrimPrefix(ref.Value, "refs/heads/"))
	}
	// A bare store's HEAD names its default branch; a remote's HEAD names the
	// upstream default. Either may be absent, which protects nothing extra.
	if name, err := managedworkspace.ReadGit(ctx, r.CommonDir, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		protected = append(protected, name)
	}
	if name, err := managedworkspace.ReadGit(ctx, r.CommonDir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		protected = append(protected, strings.TrimPrefix(name, "origin/"))
	}
	if slices.Contains(protected, branch) {
		return false
	}
	tip, err := managedworkspace.RefTip(ctx, r.CommonDir, "refs/heads/"+branch)
	return err == nil && tip != ""
}

func (e *Executor) cleanup(ctx context.Context, req taskworkspace.Request) taskworkspace.Record {
	j := &e.journal
	if j.State == "removed" {
		return j.Record
	}
	if len(j.Uses) > 0 || e.n.agentRunsIn(j.Plan.RootPath) {
		result := j.Record
		result.Error = taskworkspace.Failure("worktree_in_use", "cleanup", j.OperationID, "", j.Plan.RootPath)
		return result
	}
	if !e.owned(j.Plan.RootPath) {
		if _, err := os.Lstat(j.Plan.RootPath); !errors.Is(err, os.ErrNotExist) || j.Cleanup == nil && !e.hasNoResources(j.Plan.RootPath) {
			return e.fail("identity_mismatch", "cleanup", "", j.Plan.RootPath)
		}
	}
	if j.Cleanup != nil {
		for i := range j.Repositories {
			r := &j.Repositories[i]
			if !r.Removed && r.State == "ready" {
				if _, err := os.Lstat(r.Path); errors.Is(err, os.ErrNotExist) && e.sameGitDir(r) {
					fields, err := managedworkspace.WorktreeList(ctx, r.CommonDir)
					if err == nil && !managedworkspace.StillListed(fields, r.Path) {
						r.Removed = true
					}
				}
			}
		}
	}
	for i := range j.Repositories {
		r := &j.Repositories[i]
		if r.State == "materializing" && e.checkRegistration(ctx, r) == "" {
			id, err := FileID(r.Path)
			if err != nil {
				return e.fail("identity_mismatch", "cleanup", r.RepoID, r.Path)
			}
			j.Identities[r.Path] = id
			r.State = "ready"
		}
	}
	// Inspect all selected instances before removing any. Additional worktrees
	// remain registered and are never recursively removed with their object store.
	branchTips := make(map[string]string)
	for i := range j.Repositories {
		r := &j.Repositories[i]
		if !r.Removed && r.State != "ready" {
			continue
		}
		if !r.Removed {
			if code := e.inspect(ctx, r); code != "" {
				return e.fail(code, "cleanup", r.RepoID, r.Path)
			}
			if r.Dirty && !req.Force {
				return e.fail("worktree_dirty", "cleanup", r.RepoID, r.Path)
			}
		}
		if req.DeleteBranch && canDeleteTaskBranch(r) {
			// A partial cleanup may have removed the worktree already. Its branch
			// still needs the same non-force protection on every retry/recovery.
			if !e.sameGitDir(r) {
				return e.fail("identity_mismatch", "cleanup", r.RepoID, r.CommonDir)
			}
			tip, err := managedworkspace.RefTip(ctx, r.CommonDir, "refs/heads/"+r.TaskBranch)
			if err != nil {
				return e.fail("inspection_failed", "cleanup", r.RepoID, r.Path)
			}
			branchTips[r.RepoID] = tip
			if !req.Force && tip != "" {
				if _, err := managedworkspace.ReadGit(ctx, r.CommonDir, "merge-base", "--is-ancestor", tip, r.ResolvedCommit); err != nil {
					return e.fail("worktree_unmerged", "cleanup", r.RepoID, r.Path)
				}
			}
		}
	}
	j.Cleanup = &taskworkspace.CleanupResult{RetainedPaths: []string{}}
	for i := range j.Repositories {
		r := &j.Repositories[i]
		stage := "cleanup"
		code := e.withStoreLock(ctx, r, func() string {
			if !e.sameGitDir(r) {
				if j.Identities[r.CommonDir] != "" || j.SharedGitIdentities[r.RepoID] != "" ||
					r.Input.Local != nil && j.LocalGitIdentity != "" {
					return "identity_mismatch"
				}
				return ""
			}
			if !r.Removed && r.State == "ready" {
				if r.WorkspaceOrigin() == repository.WorkspaceOriginSharedStore {
					if code := e.ownershipProblem(r.Path); code != "" {
						return code
					}
					if code := e.checkRegistration(ctx, r); code != "" {
						return code
					}
				}
				if !managedworkspace.RemoveCheckout(ctx, r.CommonDir, r.Path, req.Force, e.git) {
					return "cleanup_failed"
				}
				r.Removed = true
				if err := e.save(); err != nil {
					return "persistence_failed"
				}
			}
			if req.DeleteBranch && r.Removed && canDeleteTaskBranch(r) {
				stage = "branch"
				if code := managedworkspace.DeleteTaskBranch(ctx, r.CommonDir, r.TaskBranch, branchTips[r.RepoID], req.Force, e.git); code != "" {
					return code
				}
				r.BranchDeleted = true
				if err := e.save(); err != nil {
					return "persistence_failed"
				}
			}
			j.Cleanup.RetainedPaths = append(j.Cleanup.RetainedPaths, r.CommonDir)
			return ""
		})
		if code != "" {
			return e.fail(code, stage, r.RepoID, r.Path)
		}
	}
	// Only remove an empty container. Unknown files survive even with force,
	// which has the same worktree/branch scope as the existing product command.
	if _, err := os.Lstat(j.Plan.RootPath); err == nil {
		for _, r := range j.Repositories {
			if r.Path == j.Plan.RootPath && r.Removed {
				return e.fail("cleanup_retained", "cleanup", "", j.Plan.RootPath)
			}
		}
		if !e.owned(j.Plan.RootPath) {
			return e.fail("identity_mismatch", "cleanup", "", j.Plan.RootPath)
		}
		if err = syscall.Rmdir(j.Plan.RootPath); err != nil {
			return e.fail("cleanup_retained", "cleanup", "", j.Plan.RootPath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return e.fail("cleanup_failed", "cleanup", "", j.Plan.RootPath)
	}
	j.State = "removed"
	j.Error = nil
	j.Cleanup.Removed = true
	return j.Record
}

func canDeleteTaskBranch(r *taskworkspace.Instance) bool {
	return !r.BranchDeleted && (r.Input.Local == nil || !r.Input.Local.ExistingBranch)
}
