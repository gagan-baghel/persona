package local

// worktree.reclaim is the compatibility RPC for older Managers. A path
// identifies only an owned, registered checkout on the exact task branch.

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
)

// taskBranchPrefix is the branch prefix of a task's own worktree (the manager's "task/<to-do id>").
const taskBranchPrefix = "task/"

// The refusals of worktree.reclaim; not_our_worktree and reclaim_branch never change for the folder, the others may.
const (
	ReclaimNotOurs     = "not_our_worktree"
	ReclaimBranch      = "reclaim_branch"
	ReclaimDirty       = "reclaim_dirty"
	ReclaimOperation   = "reclaim_operation"
	ReclaimLocked      = "reclaim_locked"
	ReclaimUnpushed    = "reclaim_unpushed"
	ReclaimInUse       = "reclaim_in_use"
	ReclaimBusyProcess = "reclaim_busy_process"
	reclaimFailed      = "reclaim_failed"
)

// WorktreeReclaim removes the closed task's worktree at path when nothing would be lost (see the top of this file).
func (n *Service) WorktreeReclaim(ctx context.Context, path, branch string) (proto.WorktreeReclaimed, error) {
	res, err := n.reclaimWorktree(ctx, path, branch)
	if err != nil {
		n.logf("worktree %s: kept, not reclaimed: %v", path, err)
	} else {
		n.logf("worktree %s: reclaimed for its closed task (branch %s kept)", res.Path, res.Branch)
	}
	return res, err
}

func (n *Service) reclaimWorktree(ctx context.Context, path, branch string) (proto.WorktreeReclaimed, error) {
	var res proto.WorktreeReclaimed
	p := proto.ExpandHome(strings.TrimSpace(path), n.home)
	branch = strings.TrimSpace(branch)
	if p == "" || !filepath.IsAbs(p) {
		return res, worktreeRefusal(ReclaimNotOurs, "this folder is not a worktree Persona made", refusalData{})
	}
	if err := n.GuardBackendDeletion(p); err != nil {
		return res, err
	}
	if !strings.HasPrefix(branch, taskBranchPrefix) || len(branch) == len(taskBranchPrefix) {
		return res, worktreeRefusal(ReclaimBranch, "only a task's own branch (task/…) is reclaimed", refusalData{Branch: &branch})
	}
	st, err := n.host.LocalStatus(ctx, p)
	if err != nil {
		return res, worktreeRefusal(reclaimFailed, err.Error(), refusalData{})
	}
	if !st.Worktree || !st.Ours || st.Root == "" || realPath(filepath.Clean(p)) != realPath(st.Path) {
		return res, worktreeRefusal(ReclaimNotOurs, "this folder is not a worktree Persona made", refusalData{})
	}
	if st.Branch != branch {
		return res, worktreeRefusal(ReclaimBranch, "the worktree is on another branch", refusalData{Branch: &st.Branch, Want: branch})
	}
	res.Path, res.Branch = st.Path, st.Branch
	common, err := AbsGit(ctx, st.Path, "--git-common-dir")
	if err != nil || managedworkspace.NoLinks(st.Path) != nil || managedworkspace.CheckRegistration(ctx, st.Path, common, false) != "" {
		return res, worktreeRefusal(ReclaimNotOurs, "the worktree registration could not be verified", refusalData{})
	}
	if code := managedworkspace.ReclaimProblem(ctx, st.Path, common); code != "" {
		switch code {
		case "git_operation_in_progress":
			return res, worktreeRefusal(ReclaimOperation, "a git operation is under way in the worktree", refusalData{})
		case "worktree_locked":
			return res, worktreeRefusal(ReclaimLocked, "the worktree is locked", refusalData{})
		case "worktree_dirty", "worktree_ignored_files", "worktree_index_unverified":
			return res, worktreeRefusal(ReclaimDirty, "the worktree has changes or local files", refusalData{})
		default:
			return res, worktreeRefusal(reclaimFailed, "the worktree could not be inspected", refusalData{})
		}
	}
	head, err := managedworkspace.ReadGit(ctx, st.Path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return res, worktreeRefusal(reclaimFailed, "the worktree commit could not be inspected", refusalData{})
	}
	listing, err := GitTimed(ctx, common, time.Minute, "ls-remote", "--heads", "--", "origin")
	if err != nil || managedworkspace.VerifyUpstreamHead(ctx, common, head, listing, nil) != "" {
		return res, worktreeRefusal(ReclaimUnpushed, "the worktree commit could not be verified on origin", refusalData{})
	}
	if n.agentRunsIn(st.Path) {
		return res, worktreeRefusal(ReclaimInUse, "an agent still runs in this worktree", refusalData{})
	}
	if busy, err := n.host.ProcessBusy(ctx, st.Path); err != nil || busy {
		var data refusalData
		if err != nil {
			data.Error = err.Error()
		}
		return res, worktreeRefusal(ReclaimBusyProcess, "a process still works in this worktree, or the node could not tell", data)
	}
	removed, err := n.host.RemoveWorktree(ctx, st.Path)
	if err != nil {
		return res, err
	}
	if !removed.Removed {
		return res, worktreeRefusal(reclaimFailed, "the worktree was not removed", refusalData{})
	}
	res.Removed = true
	if _, err := Git(ctx, st.Root, "worktree", "prune"); err != nil {
		n.logf("worktree %s: removed, but git worktree prune failed: %s", st.Path, GitFailure(err))
	}
	return res, nil
}
