package local

// Cached folders in a new worktree (#23207, docs/integrations/terminal.md "Cached folders in a new worktree"): a
// checkout has no dependency or build caches (node_modules, .venv, target), so the first install or build in every new
// worktree starts from nothing, and each finished one leaves another full copy on the disk. .worktreeinclude
// (worktree_include.go) is for small files and copies them byte for byte, within 64 MiB. The repository's
// .worktreeclone names folders (or files) to bring along as copy-on-write clones instead, an idea taken from
// Worktrunk's copy-ignored step:
//
//   - one path per line, relative to the top of the main checkout; `*`, `?` and `[…]` match within one component
//     (`packages/*/node_modules`), `**` is not supported; `#` starts a comment;
//   - an entry is cloned only when it is a real folder or regular file in the main checkout, no component of its path
//     is a symbolic link on either side, it is untracked and ignored there and ignored in the new checkout too, and the
//     new checkout has nothing at that path yet: nothing cloned can be committed, overwrite a file, or reach outside
//     the checkout or into .git;
//   - macOS clones with clonefile(2) (APFS: no extra blocks, milliseconds for a whole tree); Linux copies with
//     `cp -a --reflink=auto` only once a clone ioctl has proved the two folders share a file system that can reflink;
//     anywhere else, or when cloning is refused (another volume, HFS+, ext4), the entry is left out. Never a full copy;
//   - lock files and live endpoints a running tool left inside a cloned tree (.cargo-lock, *.pid, sockets…) are
//     removed from the clone, so the new worktree's tools do not wait on a lock nobody holds there.
//
// Nothing here fails the worktree: what was cloned or left out is logged and the Agent starts without it.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// worktreeCloneFile is the list's name, at the top of the main checkout.
const worktreeCloneFile = ".worktreeclone"

// The bounds of one clone pass (variables: tests lower them).
var (
	worktreeCloneMaxEntries       = 64       // entries after the patterns are matched
	worktreeCloneMaxList    int64 = 64 << 10 // the size of .worktreeclone itself
	worktreeCloneTimeout          = 2 * time.Minute
)

// errCloneUnsupported: this computer or these two folders cannot clone without copying the data.
var errCloneUnsupported = errors.New("copy-on-write clones are not supported here")

// cloneEntry clones the entry name of the folder srcDir into the folder destDir, where nothing is at name yet, without
// following a link at name. A platform that cannot clone answers errCloneUnsupported, and leaves nothing behind.
// A variable: tests replace it.
var cloneEntry = platformCloneEntry

// worktreeCloneReport counts what cloneWorktreeCaches did: entries cloned, entries the checkout already had, entries
// left out (not ignored, tracked, a link, not supported), and lock files removed from the clones.
type worktreeCloneReport struct {
	cloned, kept, skipped, locks int
	unsupported                  bool
}

// cloneLocalCaches clones into the checkout dest the entries src's .worktreeclone names, and logs what it did.
func (n *Service) cloneLocalCaches(ctx context.Context, src, dest string) {
	rep, err := cloneWorktreeCaches(ctx, src, dest)
	if err != nil {
		n.logf("worktree %s: cached folders from %s: %v", dest, src, err)
	}
	if rep.cloned+rep.kept+rep.skipped > 0 {
		note := ""
		if rep.unsupported {
			note = " (this file system cannot clone copy-on-write)"
		}
		n.logf("worktree %s: cloned %d entries that %s names from %s, kept %d already there, left out %d%s, removed %d lock files",
			dest, rep.cloned, worktreeCloneFile, src, rep.kept, rep.skipped, note, rep.locks)
	}
}

// cloneWorktreeCaches clones into the checkout dest the entries src's .worktreeclone names (see the top of this file).
// src and dest must be the tops of two checkouts of one repository. No list at src is nothing to do.
func cloneWorktreeCaches(ctx context.Context, src, dest string) (worktreeCloneReport, error) {
	var rep worktreeCloneReport
	if !filepath.IsAbs(src) || !filepath.IsAbs(dest) {
		return rep, errors.New("source and checkout must be absolute paths")
	}
	srcRoot, err := os.OpenRoot(src)
	if err != nil {
		return rep, err
	}
	defer srcRoot.Close()
	switch fi, err := srcRoot.Lstat(worktreeCloneFile); {
	case errors.Is(err, fs.ErrNotExist):
		return rep, nil
	case err != nil:
		return rep, err
	case !fi.Mode().IsRegular() || fi.Size() > worktreeCloneMaxList:
		return rep, fmt.Errorf("%s is not a regular file of at most %d bytes", worktreeCloneFile, worktreeCloneMaxList)
	}
	list, err := srcRoot.ReadFile(worktreeCloneFile)
	if err != nil {
		return rep, err
	}
	if realPath(src) == realPath(dest) {
		return rep, nil
	}
	ctx, cancel := context.WithTimeout(ctx, worktreeCloneTimeout)
	defer cancel()
	if err := sameRepository(ctx, src, dest); err != nil {
		return rep, err
	}
	destRoot, err := os.OpenRoot(dest)
	if err != nil {
		return rep, err
	}
	defer destRoot.Close()

	patterns, bad := parseCloneList(string(list))
	rep.skipped += bad
	entries, more := expandClonePatterns(srcRoot, patterns, worktreeCloneMaxEntries)
	if more {
		rep.skipped++
	}
	// What git ignores, asked once per side, and only about paths with no link on the way there (git refuses a path
	// beyond a link): a folder as "dir/", so a folder-only pattern matches it.
	var candidates []cloneItem
	for _, e := range entries {
		if cloneSourceOK(srcRoot, e) {
			candidates = append(candidates, e)
		} else {
			rep.skipped++
		}
	}
	srcIgnored, err := includeIgnored(ctx, src, cloneQueries(candidates))
	if err != nil {
		return rep, err
	}
	var todo []cloneItem
	for _, e := range candidates {
		switch {
		case !srcIgnored[e.query()]:
			rep.skipped++ // the user keeps it in sight of git
		case !dirsIn(destRoot, e.rel):
			rep.skipped++
		case existsIn(destRoot, e.rel):
			rep.kept++
		default:
			todo = append(todo, e)
		}
	}
	destIgnored, err := includeIgnored(ctx, dest, cloneQueries(todo))
	if err != nil {
		return rep, err
	}
	var errs []error
	for _, e := range todo {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		if !destIgnored[e.query()] || existsIn(destRoot, e.rel) {
			rep.skipped++ // the new branch does not ignore it, or a clone before brought it
			continue
		}
		if tracked, err := cloneTracked(ctx, src, e.rel); err != nil || tracked {
			rep.skipped++ // a folder holding a tracked file is the checkout's, not a cache
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", e.rel, err))
			}
			continue
		}
		if err := cloneOne(ctx, srcRoot, destRoot, src, dest, e); err != nil {
			rep.skipped++
			if errors.Is(err, errCloneUnsupported) {
				rep.unsupported = true
				continue
			}
			errs = append(errs, fmt.Errorf("%s: %w", e.rel, err))
			continue
		}
		rep.cloned++
		removed, err := removeCloneLocks(ctx, filepath.Join(dest, filepath.FromSlash(e.rel)))
		rep.locks += removed
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: lock files: %w", e.rel, err))
		}
	}
	return rep, errors.Join(errs...)
}

// cloneItem is one entry to clone: its slash-separated path in the checkout, and whether it is a folder.
type cloneItem struct {
	rel string
	dir bool
}

// cloneQueries are the paths to ask git about for items.
func cloneQueries(items []cloneItem) []string {
	out := make([]string, 0, len(items))
	for _, e := range items {
		out = append(out, e.query())
	}
	return out
}

// query is the path to ask git about: a folder with its slash.
func (e cloneItem) query() string {
	if e.dir {
		return e.rel + "/"
	}
	return e.rel
}

// parseCloneList reads .worktreeclone: the valid patterns, in order and without repeats, and how many lines were
// refused (absolute or escaping paths, "..", ".git", "**", backslashes, negations).
func parseCloneList(list string) (patterns []string, bad int) {
	for _, line := range strings.Split(list, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		p := strings.TrimSuffix(strings.TrimPrefix(line, "/"), "/")
		if !clonePatternOK(p) {
			bad++
			continue
		}
		if !slices.Contains(patterns, p) {
			patterns = append(patterns, p)
		}
	}
	return patterns, bad
}

// clonePatternOK: p is a clean relative path inside the checkout and out of its .git, whose components may hold
// `*`, `?` and `[…]` but never `**`, a backslash, or a leading "!".
func clonePatternOK(p string) bool {
	if p == "" || p[0] == '!' || strings.ContainsAny(p, "\\\x00") || strings.Contains(p, "**") {
		return false
	}
	if path.Clean(p) != p || !filepath.IsLocal(filepath.FromSlash(p)) {
		return false
	}
	for _, c := range strings.Split(p, "/") {
		if c == "." || c == ".." || strings.EqualFold(c, ".git") {
			return false
		}
		if _, err := path.Match(c, ""); err != nil {
			return false // a malformed [ class
		}
	}
	return true
}

// expandClonePatterns matches the patterns against the main checkout, one component at a time, never through a link:
// the real folders and regular files they name, sorted (a folder before what is inside it), at most limit; more says
// there were others.
func expandClonePatterns(root *os.Root, patterns []string, limit int) (items []cloneItem, more bool) {
	seen := map[string]bool{}
	for _, p := range patterns {
		matches := []string{""}
		for _, c := range strings.Split(p, "/") {
			var next []string
			for _, dir := range matches {
				names := []string{c}
				if strings.ContainsAny(c, "*?[") {
					names = cloneDirMatches(root, dir, c)
				}
				for _, name := range names {
					next = append(next, path.Join(dir, name))
				}
			}
			matches = next
		}
		for _, m := range matches {
			if seen[m] || !includePathOK(m) {
				continue
			}
			fi, err := root.Lstat(filepath.FromSlash(m))
			if err != nil || !(fi.IsDir() || fi.Mode().IsRegular()) {
				continue
			}
			seen[m] = true
			items = append(items, cloneItem{rel: m, dir: fi.IsDir()})
		}
	}
	slices.SortFunc(items, func(a, b cloneItem) int { return strings.Compare(a.rel, b.rel) })
	if len(items) > limit {
		return items[:limit], true
	}
	return items, false
}

// cloneDirMatches are the names in the folder dir of root that match pattern, when dir is a real folder and not .git.
func cloneDirMatches(root *os.Root, dir, pattern string) []string {
	name := "."
	if dir != "" {
		name = filepath.FromSlash(dir)
		if fi, err := root.Lstat(name); err != nil || !fi.IsDir() {
			return nil
		}
	}
	f, err := root.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return nil
	}
	var out []string
	for _, n := range names {
		if ok, _ := path.Match(pattern, n); ok && !strings.EqualFold(n, ".git") {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// cloneSourceOK: e is still what it was in the main checkout (a real folder, or a regular file), and every folder on
// its way there is a real folder.
func cloneSourceOK(root *os.Root, e cloneItem) bool {
	if !dirsIn(root, e.rel) {
		return false
	}
	fi, err := root.Lstat(filepath.FromSlash(e.rel))
	if err != nil {
		return false
	}
	if e.dir {
		return fi.IsDir()
	}
	return fi.Mode().IsRegular()
}

// cloneTracked: git tracks a file at rel, or anywhere under it, in the checkout dir.
func cloneTracked(ctx context.Context, dir, rel string) (bool, error) {
	cmd := includeGit(ctx, dir, "ls-files", "-z", "--", rel)
	out, err := cmd.Output()
	if err != nil {
		return false, err
	}
	return len(out) > 0, nil
}

// cloneOne makes the parent folders of e in destRoot as the main checkout has them and clones e into them.
func cloneOne(ctx context.Context, srcRoot, destRoot *os.Root, src, dest string, e cloneItem) error {
	if !dirsIn(destRoot, e.rel) || !cloneSourceOK(srcRoot, e) {
		return errIncludeSkip // changed since it was checked
	}
	parent := path.Dir(e.rel)
	if err := includeMkdirs(srcRoot, destRoot, parent); err != nil {
		return err
	}
	if parent == "." {
		parent = ""
	}
	return cloneEntry(ctx, filepath.Join(src, filepath.FromSlash(parent)), filepath.Join(dest, filepath.FromSlash(parent)), path.Base(e.rel))
}

// cloneLockName: a file a running tool keeps while it works, which means nothing in another checkout and would make
// the tool there wait or refuse: Cargo's build locks, a generic .lock / LOCK file, Gradle's *.lck, a process id file,
// Git's index.lock inside a dependency's own repository.
func cloneLockName(name string) bool {
	switch name {
	case ".cargo-lock", ".lock", "LOCK", "index.lock":
		return true
	}
	return strings.HasSuffix(name, ".lck") || strings.HasSuffix(name, ".pid") ||
		(strings.HasPrefix(name, ".cargo-") && strings.HasSuffix(name, "-lock"))
}

// removeCloneLocks removes, under the cloned entry at p, the lock files (cloneLockName) and every entry that is not a
// folder, a regular file or a link (a socket, a named pipe, a device), and reports how many. Links are not followed.
func removeCloneLocks(ctx context.Context, p string) (int, error) {
	removed := 0
	err := filepath.WalkDir(p, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		t := d.Type()
		special := !t.IsDir() && !t.IsRegular() && t&fs.ModeSymlink == 0
		if special || !t.IsDir() && t&fs.ModeSymlink == 0 && cloneLockName(d.Name()) {
			if err := os.Remove(name); err != nil {
				return err
			}
			removed++
		}
		return nil
	})
	return removed, err
}
