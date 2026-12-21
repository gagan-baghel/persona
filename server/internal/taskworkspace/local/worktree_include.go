package local

// Local files in a new worktree (#20492, docs/integrations/terminal.md "Local files in a new worktree"): a checkout has
// only tracked files, so the settings a repository keeps out of Git (.env, signing configuration, local config) are
// missing from every worktree, and a build or test there fails until someone copies them. The repository's
// .worktreeinclude names them, in gitignore syntax: the file Claude Code reads for the worktrees it makes, so one file
// serves both. Every worktree the node makes, or asks its engine to make, gets the files that match a pattern there
// and that Git ignores, copied from the repository's main checkout:
//
//   - Git's own matcher decides (`ls-files --others --ignored --exclude-from`), negations included; a tracked file is
//     never copied, and neither is one the new checkout does not ignore (its branch's .gitignore may differ), so
//     nothing copied can be committed there;
//   - only regular files, inside the repository on both sides: no symbolic link, no path through one, nothing in .git;
//   - a file the checkout already has is kept as it is;
//   - at most worktreeIncludeMaxFiles files and worktreeIncludeMaxBytes bytes in all, within worktreeIncludeTimeout;
//     the rest is left out and counted.
//
// Nothing here fails the worktree: what could not be copied is logged and the Agent starts without it.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// WorktreeIncludeFile is the list's name, at the top of the main checkout.
const WorktreeIncludeFile = ".worktreeinclude"

// The bounds of one copy (variables: tests lower them).
var (
	worktreeIncludeMaxFiles        = 1000
	worktreeIncludeMaxBytes  int64 = 64 << 20
	worktreeIncludeMaxListed       = 4000     // candidates read from git before the checks
	worktreeIncludeMaxList   int64 = 64 << 10 // the size of .worktreeinclude itself
	worktreeIncludeTimeout         = 30 * time.Second
)

// worktreeIncludeReport counts what copyWorktreeIncludes did: files copied, files the checkout already had, and files
// left out (not ignored in the new checkout, not a regular file, a path through a link, over a limit).
type worktreeIncludeReport struct {
	copied, kept, skipped int
	bytes                 int64
}

// WorktreeLocalFiles copies into the checkout at dest the ignored files the .worktreeinclude of root's repository
// names, from its main checkout (worktreeIncludeSource), and logs what it did. It never fails its caller.
func (n *Service) WorktreeLocalFiles(ctx context.Context, root, dest string) {
	if root == "" || dest == "" {
		return
	}
	n.CopyLocalFiles(ctx, worktreeIncludeSource(ctx, root), dest)
}

// CopyLocalFiles is WorktreeLocalFiles from the checkout src: first the copy-on-write clones .worktreeclone names
// (worktree_clone.go), then the files .worktreeinclude names, which keep whatever a clone already brought.
func (n *Service) CopyLocalFiles(ctx context.Context, src, dest string) {
	n.cloneLocalCaches(ctx, src, dest)
	n.seedWorktreeTargetCache(ctx, src, dest)
	rep, err := copyWorktreeIncludes(ctx, src, dest)
	if err != nil {
		n.logf("worktree %s: local files from %s: %v", dest, src, err)
	}
	if rep.copied+rep.skipped > 0 {
		n.logf("worktree %s: copied %d local files (%d bytes) that %s names from %s, kept %d already there, left out %d",
			dest, rep.copied, rep.bytes, WorktreeIncludeFile, src, rep.kept, rep.skipped)
	}
}

// worktreeIncludeSource is the checkout local files come from: the main checkout of the repository root is in, where
// the user keeps them; root itself when the repository has none (a bare one) or git cannot tell.
func worktreeIncludeSource(ctx context.Context, root string) string {
	if common, err := AbsGit(ctx, root, "--git-common-dir"); err == nil {
		if main := WorktreeMainCheckout(ctx, common); main != "" {
			return main
		}
	}
	return root
}

// WorktreeMainCheckout is the main checkout of the repository whose Git directory is common; "" for a bare one.
func WorktreeMainCheckout(ctx context.Context, common string) string {
	if filepath.Base(common) != ".git" {
		return ""
	}
	main := realPath(filepath.Dir(common))
	if top, err := AbsGit(ctx, main, "--show-toplevel"); err != nil || top != main {
		return ""
	}
	return main
}

// copyWorktreeIncludes copies into the checkout dest the files src's .worktreeinclude names that git ignores on both
// sides (see the top of this file). src and dest must be the tops of two checkouts of one repository. No list at src
// is nothing to do.
func copyWorktreeIncludes(ctx context.Context, src, dest string) (worktreeIncludeReport, error) {
	var rep worktreeIncludeReport
	if !filepath.IsAbs(src) || !filepath.IsAbs(dest) {
		return rep, errors.New("source and checkout must be absolute paths")
	}
	srcRoot, err := os.OpenRoot(src)
	if err != nil {
		return rep, err
	}
	defer srcRoot.Close()
	switch fi, err := srcRoot.Lstat(WorktreeIncludeFile); {
	case errors.Is(err, fs.ErrNotExist):
		return rep, nil
	case err != nil:
		return rep, err
	case !fi.Mode().IsRegular() || fi.Size() > worktreeIncludeMaxList:
		return rep, fmt.Errorf("%s is not a regular file of at most %d bytes", WorktreeIncludeFile, worktreeIncludeMaxList)
	}
	list, err := srcRoot.ReadFile(WorktreeIncludeFile)
	if err != nil {
		return rep, err
	}
	if realPath(src) == realPath(dest) {
		return rep, nil
	}
	ctx, cancel := context.WithTimeout(ctx, worktreeIncludeTimeout)
	defer cancel()
	if err := sameRepository(ctx, src, dest); err != nil {
		return rep, err
	}
	destRoot, err := os.OpenRoot(dest)
	if err != nil {
		return rep, err
	}
	defer destRoot.Close()

	args := []string{"ls-files", "-z", "--others", "--ignored", "--exclude-from=" + filepath.Join(src, WorktreeIncludeFile)}
	if specs := includePathspecs(string(list)); specs != nil {
		args = append(append(args, "--"), specs...)
	}
	named, more, err := includeList(ctx, src, worktreeIncludeMaxListed, args...)
	if err != nil {
		return rep, err
	}
	if more {
		rep.skipped++ // at least one more than the listing kept
	}
	ignored, err := includeIgnored(ctx, src, named)
	if err != nil {
		return rep, err
	}
	var todo []string
	for _, rel := range named {
		switch {
		case !ignored[rel]:
			continue // matched, but the user tracks it or keeps it in sight of git: not a local file
		case !includePathOK(rel) || !regularIn(srcRoot, rel) || !dirsIn(destRoot, rel):
			rep.skipped++
		case existsIn(destRoot, rel):
			rep.kept++
		default:
			todo = append(todo, rel)
		}
	}
	// The new checkout's own rules: its branch may not ignore what the main checkout's working tree does.
	still, err := includeIgnored(ctx, dest, todo)
	if err != nil {
		return rep, err
	}
	var errs []error
	for _, rel := range todo {
		if !still[rel] || rep.copied >= worktreeIncludeMaxFiles {
			rep.skipped++
			continue
		}
		n, err := copyIncludedFile(srcRoot, destRoot, rel, worktreeIncludeMaxBytes-rep.bytes)
		switch {
		case errors.Is(err, fs.ErrExist):
			rep.kept++
		case errors.Is(err, errIncludeSkip):
			rep.skipped++
		case err != nil:
			rep.skipped++
			errs = append(errs, fmt.Errorf("%s: %w", rel, err))
		default:
			rep.copied++
			rep.bytes += n
		}
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
	}
	return rep, errors.Join(errs...)
}

// sameRepository: src and dest are the tops of two checkouts sharing one Git directory, so a path git lists in one
// names the same file in the other. A host that made its checkout elsewhere (an Orca SSH target) fails here.
func sameRepository(ctx context.Context, src, dest string) error {
	srcTop, err1 := AbsGit(ctx, src, "--show-toplevel")
	destTop, err2 := AbsGit(ctx, dest, "--show-toplevel")
	srcCommon, err3 := AbsGit(ctx, src, "--git-common-dir")
	destCommon, err4 := AbsGit(ctx, dest, "--git-common-dir")
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return err
	}
	if srcTop != realPath(src) || destTop != realPath(dest) || srcCommon != destCommon {
		return fmt.Errorf("%s is not a checkout of the repository at %s", dest, src)
	}
	return nil
}

// includePathspecs narrows git's walk to the directories the patterns can match under, when every pattern names one:
// "config/secrets.json" and "vendor/**/config.json" look only there. nil when a pattern can match at any depth (".env",
// "**/x", "secrets/"): git walks the whole tree. Negations only take matches away and are left out.
func includePathspecs(list string) []string {
	var specs []string
	for _, line := range strings.Split(list, "\n") {
		line = strings.TrimRight(line, " \r")
		if line == "" || line[0] == '#' || line[0] == '!' {
			continue
		}
		p := strings.TrimSuffix(line, "/")
		if !strings.Contains(p, "/") {
			return nil // unanchored: any depth
		}
		var lit []string
		for _, c := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
			if c == "" || strings.ContainsAny(c, `*?[\`) {
				break
			}
			if c == "." || c == ".." {
				return nil
			}
			lit = append(lit, c)
		}
		if len(lit) == 0 {
			return nil
		}
		specs = append(specs, strings.Join(lit, "/"))
	}
	return specs
}

// includeGit is a git command for the listing: its pathspecs are literal paths, never magic (":…") or globs.
func includeGit(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := GitCmd(ctx, dir, args...)
	cmd.Env = append(cmd.Env, "GIT_LITERAL_PATHSPECS=1")
	return cmd
}

// includeList runs a NUL-separated git listing and keeps at most limit of its entries; more says there were others,
// and git is stopped there.
func includeList(ctx context.Context, dir string, limit int, args ...string) (names []string, more bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := includeGit(ctx, dir, args...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := cmd.Start(); err != nil {
		return nil, false, err
	}
	r := bufio.NewReader(stdout)
	for {
		entry, rerr := r.ReadString(0)
		if rerr != nil {
			break // the end (a last entry without its NUL is cut short and left out)
		}
		if len(names) == limit {
			more = true
			cancel()
			break
		}
		if entry = strings.TrimSuffix(entry, "\x00"); entry != "" {
			names = append(names, entry)
		}
	}
	if err := cmd.Wait(); err != nil && !more {
		return nil, false, GitFailed(ctx, args, errb.String(), err)
	}
	return names, more, nil
}

// includeIgnored is the set of paths (relative to the checkout dir, slash-separated) git ignores there. A tracked
// path is never one; a path need not exist. check-ignore takes no literal pathspecs (GIT_LITERAL_PATHSPECS makes it
// refuse every path) and matches no globs; each path goes in after "./", so a name starting with ":" is no magic, and
// comes back as it went in.
func includeIgnored(ctx context.Context, dir string, paths []string) (map[string]bool, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	args := []string{"check-ignore", "-z", "--stdin"}
	cmd := GitCmd(ctx, dir, args...)
	var in strings.Builder
	for _, p := range paths {
		in.WriteString("./" + p + "\x00")
	}
	cmd.Stdin = strings.NewReader(in.String())
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == 1 && out.Len() == 0 {
		return nil, nil // none of them is ignored
	}
	if err != nil {
		return nil, GitFailed(ctx, args, errb.String(), err)
	}
	set := map[string]bool{}
	for _, p := range strings.Split(out.String(), "\x00") {
		if p, ok := strings.CutPrefix(p, "./"); ok && p != "" {
			set[p] = true
		}
	}
	return set, nil
}

// includePathOK: rel (slash-separated, from git) stays inside the checkout and out of its .git.
func includePathOK(rel string) bool {
	if !filepath.IsLocal(filepath.FromSlash(rel)) || path.Clean(rel) != rel {
		return false
	}
	for _, c := range strings.Split(rel, "/") {
		if strings.EqualFold(c, ".git") {
			return false
		}
	}
	return true
}

// regularIn: rel is a regular file in root, not a link.
func regularIn(root *os.Root, rel string) bool {
	fi, err := root.Lstat(filepath.FromSlash(rel))
	return err == nil && fi.Mode().IsRegular()
}

// existsIn: something is at rel in root (a link counts, followed or not).
func existsIn(root *os.Root, rel string) bool {
	_, err := root.Lstat(filepath.FromSlash(rel))
	return err == nil
}

// dirsIn: each of rel's parent directories in root is a real directory or not there yet; never a link or a file.
func dirsIn(root *os.Root, rel string) bool {
	dir := path.Dir(rel)
	if dir == "." {
		return true
	}
	parts := strings.Split(dir, "/")
	for i := range parts {
		fi, err := root.Lstat(filepath.FromSlash(strings.Join(parts[:i+1], "/")))
		if errors.Is(err, fs.ErrNotExist) {
			return true
		}
		if err != nil || !fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

// errIncludeSkip: the file is left out, with nothing to report (no longer a regular file, over the byte budget).
var errIncludeSkip = errors.New("left out")

// copyIncludedFile copies rel from srcRoot to destRoot, its parent directories made with the source's permissions,
// the file with its own; never over something already there (fs.ErrExist). budget is the bytes still allowed. A file
// half copied is removed.
func copyIncludedFile(srcRoot, destRoot *os.Root, rel string, budget int64) (int64, error) {
	name := filepath.FromSlash(rel)
	in, err := srcRoot.Open(name)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return 0, err
	}
	if !st.Mode().IsRegular() || st.Size() > budget {
		return 0, errIncludeSkip
	}
	if err := includeMkdirs(srcRoot, destRoot, path.Dir(rel)); err != nil {
		return 0, err
	}
	out, err := destRoot.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(in, st.Size()))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = destRoot.Remove(name)
		return 0, err
	}
	return n, nil
}

// includeMkdirs makes the folder dir (slash-separated, "." for the top) and its parents in destRoot, each with the
// permissions of the same folder in srcRoot (and the owner's write bit). A component that is there as something other
// than a real folder, or is replaced by one meanwhile, is errIncludeSkip.
func includeMkdirs(srcRoot, destRoot *os.Root, dir string) error {
	if dir == "." || dir == "" {
		return nil
	}
	parts := strings.Split(dir, "/")
	for i := range parts {
		d := filepath.FromSlash(strings.Join(parts[:i+1], "/"))
		perm := fs.FileMode(0o755)
		if fi, err := srcRoot.Lstat(d); err == nil && fi.IsDir() {
			perm = fi.Mode().Perm() | 0o700 // the owner can still write the next file in
		}
		if err := destRoot.Mkdir(d, perm); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		if fi, err := destRoot.Lstat(d); err != nil || !fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 {
			return errIncludeSkip // replaced by something else meanwhile
		}
	}
	return nil
}
