package managedworkspace

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/repositorywire"
)

const seededCacheMarkerFile = ".persona-worktree-cache"

// ReclaimProblem checks conditions that Git's non-forced removal does not
// fully cover. In particular, an ignored file can still be the user's work.
func ReclaimProblem(ctx context.Context, checkout, common string) string {
	admin, err := ReadGit(ctx, checkout, "rev-parse", "--absolute-git-dir")
	if admin = GitPath(admin); err != nil || NoLinks(admin) != nil {
		return "inspection_failed"
	}
	for _, dir := range []string{admin, common} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return "inspection_failed"
		}
		for _, entry := range entries {
			name := entry.Name()
			if name == "locked" || strings.HasSuffix(name, ".lock") {
				return "worktree_locked"
			}
			switch name {
			case "MERGE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_START", "BISECT_LOG", "sequencer", "gc.pid":
				return "git_operation_in_progress"
			}
		}
	}
	branch, err := ReadGit(ctx, checkout, "symbolic-ref", "HEAD")
	if err != nil {
		return "inspection_failed"
	}
	if _, err = os.Lstat(filepath.Join(common, branch+".lock")); !errors.Is(err, os.ErrNotExist) {
		return "worktree_locked"
	}
	status, err := ReadGit(ctx, checkout, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored", "--ignore-submodules=none")
	if err != nil {
		return "inspection_failed"
	}
	if problem := reclaimStatusProblem(checkout, status); problem != "" {
		return problem
	}
	index, err := ReadGit(ctx, checkout, "ls-files", "-v", "-z")
	if err != nil {
		return "inspection_failed"
	}
	for line := range strings.SplitSeq(index, "\x00") {
		// Skip-worktree and assume-unchanged can make status hide local edits.
		if line != "" && line[0] != 'H' {
			return "worktree_index_unverified"
		}
	}
	return ""
}

// VerifyUpstreamHead intersects fresh remote tips with local Git ancestry.
// A managed store may fetch the advertised tips of the relevant branches
// when they are missing locally.
func VerifyUpstreamHead(ctx context.Context, common, head, listing string, fetch func(...string) (string, error), branches ...string) string {
	contains, err := ReadGit(ctx, common, "for-each-ref", "--format=%(objectname)", "--contains="+head)
	if err != nil {
		return "inspection_failed"
	}
	known := map[string]bool{head: true}
	for oid := range strings.SplitSeq(contains, "\n") {
		known[oid] = true
	}
	defaultRef, _ := ParseAdvertisement(listing, "HEAD")
	var candidates []string
	for line := range strings.SplitSeq(listing, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || !strings.HasPrefix(fields[1], "refs/heads/") || !repositorywire.FullOID(fields[0]) {
			continue
		}
		if known[fields[0]] {
			return ""
		}
		if fields[1] == defaultRef || slices.Contains(branches, fields[1]) {
			candidates = append(candidates, fields[0])
		}
	}
	if len(candidates) != 0 && fetch != nil {
		// Fetch the advertised commits without changing branch or tracking refs.
		args := []string{"fetch", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-maintenance", "--refmap=", "--", "origin"}
		if _, err := fetch(append(args, candidates...)...); err != nil {
			return "upstream_unavailable"
		}
		for _, oid := range candidates {
			if _, err := ReadGit(ctx, common, "merge-base", "--is-ancestor", head, oid); err == nil {
				return ""
			}
		}
	}
	return "worktree_unmerged"
}

func reclaimStatusProblem(checkout, status string) string {
	recs := strings.Split(status, "\x00")
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if rec == "" {
			continue
		}
		if len(rec) < 4 {
			return "worktree_dirty"
		}
		x, y := rec[0], rec[1]
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			return "worktree_dirty"
		}
		if !strings.HasPrefix(rec, "!! ") {
			return "worktree_dirty"
		}
		if !isSeededCacheIgnoredPath(checkout, rec[3:]) {
			return "worktree_ignored_files"
		}
	}
	return ""
}

func isSeededCacheIgnoredPath(checkout, rawRel string) bool {
	rel := strings.TrimSuffix(path.Clean(filepath.ToSlash(rawRel)), "/")
	if rel == "" || rel == "." || rel == ".." {
		return false
	}
	parts := strings.Split(rel, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." || seg == ".git" {
			return false
		}
	}
	var cacheRel string
	switch {
	case parts[0] == "target" || parts[0] == "node_modules":
		cacheRel = parts[0]
	case len(parts) >= 2 && parts[1] == "node_modules":
		cacheRel = parts[0] + "/" + parts[1]
	default:
		for i := 1; i < len(parts) && i <= 3; i++ {
			if parts[i] == "target" {
				cacheRel = strings.Join(parts[:i+1], "/")
				break
			}
		}
		if cacheRel == "" {
			return false
		}
	}
	if st, err := os.Lstat(checkout); err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return false
	}
	cur := checkout
	for _, seg := range strings.Split(cacheRel, "/") {
		cur = filepath.Join(cur, seg)
		st, err := os.Lstat(cur)
		if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	marker := filepath.Join(cur, seededCacheMarkerFile)
	st, err := os.Lstat(marker)
	return err == nil && st.Mode().IsRegular() && st.Mode()&os.ModeSymlink == 0
}
