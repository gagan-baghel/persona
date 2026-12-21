package managedworkspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// CheckRegistration verifies the checkout's Git layout and linked-worktree record.
func CheckRegistration(ctx context.Context, path, commonDir string, selfContained bool) string {
	for _, guarded := range []string{filepath.Join(path, ".git"), filepath.Join(commonDir, "config"), filepath.Join(commonDir, "objects"), filepath.Join(commonDir, "refs"), filepath.Join(commonDir, "worktrees")} {
		if NoLinks(guarded) != nil {
			return "git_layout_mismatch"
		}
	}
	if code := CheckWorktreeGitDir(ctx, path, commonDir); code != "" {
		return code
	}

	// Git reports the top level with the spelling the file system stores, which
	// differs from the planned one on a case-insensitive volume.
	top, err := ReadGit(ctx, path, "rev-parse", "--show-toplevel")
	if err != nil || !SamePath(filepath.Clean(top), path) {
		return "git_layout_mismatch"
	}
	registered, err := WorktreeList(ctx, commonDir)
	if err != nil || !Listed(registered, path) {
		return "git_layout_mismatch"
	}
	if selfContained && !SelfContained(commonDir) {
		return "git_layout_mismatch"
	}
	return ""
}

// CheckWorktreeGitDir verifies that the checkout uses its expected administration directory.
func CheckWorktreeGitDir(ctx context.Context, path, commonDir string) string {
	common, err := ReadGit(ctx, path, "rev-parse", "--git-common-dir")
	if err != nil {
		return "workspace_drift"
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(path, common)
	}
	common = filepath.Clean(common)
	if !SamePath(common, commonDir) {
		return "git_layout_mismatch"
	}
	dir, err := ReadGit(ctx, path, "rev-parse", "--git-dir")
	if err != nil {
		return "git_layout_mismatch"
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(path, dir)
	}
	dir = filepath.Clean(dir)
	rel, err := filepath.Rel(filepath.Join(common, "worktrees"), dir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) ||
		NoLinks(dir) != nil || NoLinks(filepath.Join(dir, "config.worktree")) != nil {
		return "git_layout_mismatch"
	}
	return ""
}

// SelfContained reports whether a Git object store is independent of external objects.
func SelfContained(commonDir string) bool {
	for _, part := range []string{filepath.Join("objects", "info", "alternates"), "shallow"} {
		data, err := os.ReadFile(filepath.Join(commonDir, part))
		if (err != nil && !errors.Is(err, os.ErrNotExist)) || len(data) > 0 {
			return false
		}
	}
	return true
}

// Listed reports whether Git registered the guarded checkout, including
// registration through a parent alias. Only Git's listing is resolved here
// (in native form, GitPath); the actual checkout and metadata paths retain
// their separate no-link checks.
func Listed(fields []string, path string) bool {
	return slices.ContainsFunc(fields, func(field string) bool {
		listed, ok := strings.CutPrefix(strings.TrimSpace(field), "worktree ")
		if !ok {
			return false
		}
		if SamePath(GitPath(listed), path) {
			return true
		}
		resolved, err := filepath.EvalSymlinks(listed)
		return err == nil && SamePath(resolved, path)
	})
}

// RefTip looks up a ref. A quiet lookup returns status 1 for a missing ref. A command failure must
// never be reported as a completed deletion when resuming a partial cleanup.
func RefTip(ctx context.Context, dir, ref string) (string, error) {
	tip, err := ReadGit(ctx, dir, "rev-parse", "--verify", "--quiet", ref)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	return tip, err
}

// WorktreeList reads `git worktree list --porcelain` split into its fields. Git before 2.36 (Debian 11 ships
// 2.30) refuses -z as a usage error (exit 129); there the newline-separated listing is read instead, which differs only
// for a path with a newline in it.
func WorktreeList(ctx context.Context, common string) ([]string, error) {
	listing, err := ReadGit(ctx, common, "worktree", "list", "--porcelain", "-z")
	if err == nil {
		return strings.Split(listing, "\x00"), nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 129 {
		return nil, err
	}
	if listing, err = ReadGit(ctx, common, "worktree", "list", "--porcelain"); err != nil {
		return nil, err
	}
	return strings.Split(listing, "\n"), nil
}

// BranchInUse checks worktree registrations. A detached worktree may still reserve a branch while rebasing or bisecting.
// Git keeps these names in the linked worktree's private administration directory.
func BranchInUse(ctx context.Context, common, ref string) (bool, error) {
	fields, err := WorktreeList(ctx, common)
	if err != nil {
		return false, err
	}
	if slices.Contains(fields, "branch "+ref) {
		return true, nil
	}
	admin := filepath.Join(common, "worktrees")
	dirs, err := os.ReadDir(admin)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, dir := range dirs {
		for _, name := range []string{"rebase-merge/head-name", "rebase-apply/head-name", "rebase-merge/update-refs", "BISECT_START"} {
			path := filepath.Join(admin, dir.Name(), name)
			if err := NoLinks(path); err != nil {
				return false, err
			}
			data, err := os.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return false, err
			}
			for line := range strings.SplitSeq(string(data), "\n") {
				line = strings.TrimSpace(line)
				if line == ref || name == "BISECT_START" && "refs/heads/"+line == ref {
					return true, nil
				}
			}
		}
	}
	return false, nil
}
