package local

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

var cowDeviceProbeCache sync.Map

func isDefaultCloneEntry() bool {
	return reflect.ValueOf(cloneEntry).Pointer() == reflect.ValueOf(platformCloneEntry).Pointer()
}

func cloneRegularFile(ctx context.Context, srcDir, destDir, name string) error {
	if isDefaultCloneEntry() {
		return platformCloneRegularFile(ctx, srcDir, destDir, name)
	}
	return cloneEntry(ctx, srcDir, destDir, name)
}

// tryCowAddWorktree accelerates `git worktree add` on copy-on-write volumes (APFS / Btrfs / XFS) by creating
// the git administrative links with `--no-checkout` and CoW-cloning clean tracked subtrees from `root`, while
// materializing only dirty/diffed/untracked paths through `git checkout-index -f -z --stdin` (skipped when zero
// paths differ). Returns (false, nil) on non-CoW volumes or unsupported repo configurations so callers fall back
// cleanly to plain `git worktree add`.
func (n *Service) tryCowAddWorktree(ctx context.Context, root, dest string, args ...string) (bool, error) {
	if n == nil || !n.state.buildCache.Load() || root == "" || dest == "" {
		return false, nil
	}
	if !cowWorktreeEligible(ctx, root, dest, args) {
		return false, nil
	}

	noCheckoutArgs := make([]string, 0, len(args)+1)
	noCheckoutArgs = append(noCheckoutArgs, args[:2]...)
	noCheckoutArgs = append(noCheckoutArgs, "--no-checkout")
	noCheckoutArgs = append(noCheckoutArgs, args[2:]...)
	if _, err := GitTimed(ctx, root, 2*time.Minute, noCheckoutArgs...); err != nil {
		return true, err
	}
	if err := cowPopulateWorktree(ctx, root, dest); err != nil {
		n.logf("worktree %s: CoW checkout fallback to git checkout: %v", dest, err)
		clearWorktreeExceptGit(dest)
		if _, coutErr := GitTimed(ctx, dest, 2*time.Minute, "checkout", "-f", "HEAD"); coutErr != nil {
			return true, coutErr
		}
	}
	return true, nil
}

func cowWorktreeEligible(ctx context.Context, root, dest string, args []string) bool {
	if len(args) < 2 || args[0] != "worktree" || args[1] != "add" {
		return false
	}
	for _, a := range args[2:] {
		if a == "--" {
			break
		}
		if a == "--no-checkout" {
			return false
		}
	}
	dstAnchor := existingDirAncestor(filepath.Dir(dest))
	var devPair [2]uint64
	var hasDevPair bool
	defaultClone := isDefaultCloneEntry()
	if defaultClone && !platformSupportsCowClone {
		return false
	}
	if defaultClone && dstAnchor != "" {
		if rInfo, err := os.Stat(root); err == nil {
			if dInfo, derr := os.Stat(dstAnchor); derr == nil {
				if rDev, _, okR := pathDevIno(root, rInfo); okR {
					if dDev, _, okD := pathDevIno(dstAnchor, dInfo); okD {
						devPair = [2]uint64{rDev, dDev}
						hasDevPair = true
						if cached, hit := cowDeviceProbeCache.Load(devPair); hit && !cached.(bool) {
							return false
						}
					}
				}
			}
		}
	}
	bareOut, err := GitTimed(ctx, root, 10*time.Second, "rev-parse", "--is-bare-repository")
	if err != nil || strings.TrimSpace(bareOut) != "false" {
		return false
	}
	if _, err := os.Lstat(filepath.Join(root, ".gitmodules")); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	commonDir, _, err := ResolveWorktreeGitInfo(ctx, root)
	if err != nil {
		return false
	}
	if repoHasSmudgeFilter(ctx, root, commonDir) {
		return false
	}
	supported := cowProbeCloneSupport(ctx, root, commonDir, dstAnchor)
	if defaultClone && hasDevPair && sameFilesystemDevice(root, commonDir) {
		cowDeviceProbeCache.Store(devPair, supported)
	}
	return supported
}

func repoHasSmudgeFilter(ctx context.Context, root, commonDir string) bool {
	for _, attrPath := range []string{
		filepath.Join(root, ".gitattributes"),
		filepath.Join(commonDir, "info", "attributes"),
	} {
		data, err := readFileBounded(attrPath, maxCacheManifestBytes)
		if err == nil && bytes.Contains(data, []byte("filter=")) {
			return true
		}
	}
	smudgeOut, err := GitTimed(ctx, root, 10*time.Second, "config", "--local", "--get-regexp", `^filter\..*\.smudge$`)
	return err == nil && strings.TrimSpace(smudgeOut) != ""
}

func cowProbeCloneSupport(ctx context.Context, root, commonDir, dstAnchor string) bool {
	if !sameFilesystemDevice(root, commonDir) || dstAnchor == "" {
		return false
	}
	srcProbeDir, err := os.MkdirTemp(commonDir, ".persona-cow-src-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(srcProbeDir)
	dstProbeDir, err := os.MkdirTemp(dstAnchor, ".persona-cow-dst-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dstProbeDir)

	probeBytes := make([]byte, 16*1024)
	if err := os.WriteFile(filepath.Join(srcProbeDir, "probe"), probeBytes, 0o644); err != nil {
		return false
	}
	return cloneEntry(ctx, srcProbeDir, dstProbeDir, "probe") == nil
}

func existingDirAncestor(dir string) string {
	cur := filepath.Clean(dir)
	for {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

type trackedGitEntry struct {
	rel  string
	mode string
}

type trackedDirNode struct {
	dirs  map[string]bool
	files []trackedGitEntry
}

func gitTimedStdin(ctx context.Context, dir string, timeout time.Duration, stdin []byte, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := GitCmd(ctx, dir, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.String(), GitFailed(ctx, args, errb.String(), err)
	}
	return out.String(), nil
}

func cowPopulateWorktree(ctx context.Context, root, dest string) error {
	srcHeadOut, err := GitTimed(ctx, root, 10*time.Second, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	destHeadOut, err := GitTimed(ctx, dest, 10*time.Second, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	srcHead := strings.TrimSpace(srcHeadOut)
	destHead := strings.TrimSpace(destHeadOut)

	skipPaths, err := collectCowSkipPaths(ctx, root, srcHead, destHead)
	if err != nil {
		return err
	}

	treeOut, err := GitTimed(ctx, dest, 30*time.Second, "ls-tree", "-r", "-z", "HEAD")
	if err != nil {
		return err
	}
	nodes, err := buildTrackedTreeNodes(treeOut)
	if err != nil {
		return err
	}

	dirtyAncestors := buildDirtyAncestorSet(skipPaths)
	var missing []string
	if err := cowCloneDir(ctx, root, dest, "", nodes, skipPaths, dirtyAncestors, &missing); err != nil {
		return err
	}

	if _, err := GitTimed(ctx, dest, 30*time.Second, "read-tree", "HEAD"); err != nil {
		return err
	}
	if len(missing) > 0 {
		var stdin bytes.Buffer
		for _, p := range missing {
			stdin.WriteString(p)
			stdin.WriteByte(0)
		}
		if _, err := gitTimedStdin(ctx, dest, time.Minute, stdin.Bytes(), "checkout-index", "-f", "-z", "--stdin"); err != nil {
			return err
		}
	}
	if _, err := GitTimed(ctx, dest, 30*time.Second, "update-index", "-q", "--refresh"); err != nil {
		return err
	}
	destStatus, err := GitTimed(ctx, dest, 30*time.Second, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored=matching")
	if err != nil {
		return err
	}
	if destStatus != "" {
		return errors.New("cow destination checkout is not pristine")
	}
	return nil
}

func collectCowSkipPaths(ctx context.Context, root, srcHead, destHead string) (map[string]bool, error) {
	skip := make(map[string]bool)
	statusOut, err := GitTimed(ctx, root, 30*time.Second, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignored=matching")
	if err != nil {
		return nil, err
	}
	recs := strings.Split(statusOut, "\x00")
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if len(rec) < 4 {
			continue
		}
		x, y := rec[0], rec[1]
		p := strings.TrimSuffix(path.Clean(filepath.ToSlash(rec[3:])), "/")
		if p != "" && p != "." {
			skip[p] = true
		}
		if (x == 'R' || x == 'C' || y == 'R' || y == 'C') && i+1 < len(recs) {
			i++
			orig := strings.TrimSuffix(path.Clean(filepath.ToSlash(recs[i])), "/")
			if orig != "" && orig != "." {
				skip[orig] = true
			}
		}
	}
	if srcHead != destHead {
		diffOut, err := GitTimed(ctx, root, 30*time.Second, "diff", "--no-renames", "--name-only", "-z", srcHead, destHead)
		if err != nil {
			return nil, err
		}
		for _, p := range strings.Split(diffOut, "\x00") {
			p = strings.TrimSuffix(path.Clean(filepath.ToSlash(p)), "/")
			if p != "" && p != "." {
				skip[p] = true
			}
		}
	}
	return skip, nil
}

func buildTrackedTreeNodes(lsTreeOut string) (map[string]*trackedDirNode, error) {
	nodes := map[string]*trackedDirNode{
		"": {dirs: make(map[string]bool)},
	}
	ensureNode := func(dir string) *trackedDirNode {
		n, ok := nodes[dir]
		if !ok {
			n = &trackedDirNode{dirs: make(map[string]bool)}
			nodes[dir] = n
		}
		return n
	}
	for _, rec := range strings.Split(lsTreeOut, "\x00") {
		if rec == "" {
			continue
		}
		meta, rel, ok := strings.Cut(rec, "\t")
		if !ok || rel == "" {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) == 0 {
			continue
		}
		mode := fields[0]
		if mode == "160000" {
			return nil, errors.New("submodule gitlink present")
		}
		slashRel := path.Clean(filepath.ToSlash(rel))
		parent := path.Dir(slashRel)
		if parent == "." {
			parent = ""
		}
		parentNode := ensureNode(parent)
		parentNode.files = append(parentNode.files, trackedGitEntry{rel: slashRel, mode: mode})

		cur := ""
		if parent != "" {
			for _, seg := range strings.Split(parent, "/") {
				next := seg
				if cur != "" {
					next = cur + "/" + seg
				}
				ensureNode(cur).dirs[next] = true
				ensureNode(next)
				cur = next
			}
		}
	}
	return nodes, nil
}

func buildDirtyAncestorSet(skipPaths map[string]bool) map[string]bool {
	ancestors := map[string]bool{"": true}
	for p := range skipPaths {
		ancestors[p] = true
		cur := path.Dir(p)
		for cur != "." && cur != "" && cur != "/" {
			ancestors[cur] = true
			cur = path.Dir(cur)
		}
	}
	return ancestors
}

func cowCloneDir(ctx context.Context, root, dest, relDir string, nodes map[string]*trackedDirNode, skipPaths, dirtyAncestors map[string]bool, missing *[]string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	node, ok := nodes[relDir]
	if !ok {
		return nil
	}
	dstDir := dest
	srcDir := root
	if relDir != "" {
		dstDir = filepath.Join(dest, filepath.FromSlash(relDir))
		srcDir = filepath.Join(root, filepath.FromSlash(relDir))
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return err
		}
	}

	childDirs := make([]string, 0, len(node.dirs))
	for d := range node.dirs {
		childDirs = append(childDirs, d)
	}
	slices.Sort(childDirs)

	for _, childRel := range childDirs {
		if !dirtyAncestors[childRel] && !skipPaths[childRel] {
			srcChild := filepath.Join(root, filepath.FromSlash(childRel))
			if info, err := os.Lstat(srcChild); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
				if err := cloneEntry(ctx, srcDir, dstDir, path.Base(childRel)); err != nil {
					return err
				}
				continue
			}
		}
		if err := cowCloneDir(ctx, root, dest, childRel, nodes, skipPaths, dirtyAncestors, missing); err != nil {
			return err
		}
	}

	for _, f := range node.files {
		if skipPaths[f.rel] {
			*missing = append(*missing, f.rel)
			continue
		}
		name := path.Base(f.rel)
		srcPath := filepath.Join(srcDir, name)
		info, err := os.Lstat(srcPath)
		if err != nil {
			*missing = append(*missing, f.rel)
			continue
		}
		if f.mode == "120000" {
			if info.Mode()&os.ModeSymlink == 0 {
				*missing = append(*missing, f.rel)
				continue
			}
			target, err := os.Readlink(srcPath)
			if err != nil {
				*missing = append(*missing, f.rel)
				continue
			}
			_ = os.Remove(filepath.Join(dstDir, name))
			if err := os.Symlink(target, filepath.Join(dstDir, name)); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			*missing = append(*missing, f.rel)
			continue
		}
		if err := cloneRegularFile(ctx, srcDir, dstDir, name); err != nil {
			return err
		}
	}
	return nil
}

func clearWorktreeExceptGit(dest string) {
	entries, err := os.ReadDir(dest)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Name() == ".git" {
			continue
		}
		_ = removeTreeForced(filepath.Join(dest, e.Name()))
	}
}
