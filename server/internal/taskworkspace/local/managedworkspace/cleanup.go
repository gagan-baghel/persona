package managedworkspace

import (
	"context"
	"errors"
	"os"
)

// RemoveCheckout removes a registered worktree and verifies the checkout is gone.
func RemoveCheckout(ctx context.Context, common, path string, force bool, git func(context.Context, string, ...string) (string, error)) bool {
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	if _, err := git(ctx, common, append(args, "--", path)...); err != nil {
		return false
	}
	_, err := os.Lstat(path)
	return errors.Is(err, os.ErrNotExist)
}

// DeleteTaskBranch removes the task branch after its worktree is gone. A
// non-force deletion requires the inspected tip and a branch free for removal.
func DeleteTaskBranch(ctx context.Context, common, branch, inspectedTip string, force bool, git func(context.Context, string, ...string) (string, error)) string {
	ref := "refs/heads/" + branch
	tip, err := RefTip(ctx, common, ref)
	if err != nil {
		return "inspection_failed"
	}
	if tip == "" {
		return ""
	}
	args := []string{"branch", "-D", "--", branch}
	if !force {
		if tip != inspectedTip {
			return "worktree_unmerged"
		}
		busy, err := BranchInUse(ctx, common, ref)
		if err != nil {
			return "inspection_failed"
		}
		if busy {
			return "worktree_in_use"
		}
		// update-ref checks the expected tip atomically.
		args = []string{"update-ref", "--no-deref", "-d", ref, tip}
	}
	if _, err := git(ctx, common, args...); err != nil {
		return "cleanup_failed"
	}
	return ""
}
