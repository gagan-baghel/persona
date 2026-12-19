// Package managedworkspace handles Git sources, common directories and linked
// worktrees for Node-managed tasks.
//
//persona:layer application
package managedworkspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var ErrSymlink = errors.New("symbolic link")

// NoLinks checks that an absolute path has no symlink components.
func NoLinks(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("invalid path")
	}
	next := filepath.VolumeName(path) + string(filepath.Separator)
	for _, part := range strings.Split(strings.TrimPrefix(path, next), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		next = filepath.Join(next, part)
		st, err := os.Lstat(next)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return ErrSymlink
		}
	}
	return nil
}

// SamePath reports whether two absolute paths that differ at most in
// letter case name the same existing file. Git reports a worktree's top level
// with the stored spelling and lists it with the spelling it was created with;
// on a case-insensitive volume both are the same directory. Paths that differ
// in anything but case are never the same here, which keeps the layout checks
// as strict about symlinks, mounts and moved directories as an exact match.
func SamePath(a, b string) bool {
	if a == b {
		return true
	}
	if !strings.EqualFold(a, b) {
		return false
	}
	sa, err := os.Lstat(a)
	if err != nil {
		return false
	}
	sb, err := os.Lstat(b)
	return err == nil && os.SameFile(sa, sb)
}

// GitPath is a path Git printed (`rev-parse --show-toplevel`, `worktree list`)
// in the host's native form. Git for Windows prints C:/… with forward slashes,
// which never equals the node's C:\… and which NoLinks refuses as unclean
// (#21550, #32967); elsewhere it is the path as printed. "" stays "".
func GitPath(p string) string {
	if p = strings.TrimSpace(p); p == "" {
		return ""
	}
	return filepath.Clean(filepath.FromSlash(p))
}

// StillListed reports whether `git worktree list --porcelain` still
// names path, a checkout whose directory may already be gone. A listed path
// is compared in native form (GitPath); nothing else about it is relaxed.
func StillListed(fields []string, path string) bool {
	return slices.ContainsFunc(fields, func(field string) bool {
		listed, ok := strings.CutPrefix(strings.TrimSpace(field), "worktree ")
		return ok && listed != "" && GitPath(listed) == path
	})
}

// BranchCheckedOutAt is the worktree of dir's repository that has branch checked out, "" when none does, in the
// host's native form (Git for Windows lists C:/…, #32967).
func BranchCheckedOutAt(ctx context.Context, dir, branch string, git func(context.Context, string, ...string) (string, error)) (string, error) {
	out, err := git(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	var at string
	for _, line := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			at = GitPath(p)
		} else if line == "branch refs/heads/"+branch {
			return at, nil
		}
	}
	return "", nil
}
