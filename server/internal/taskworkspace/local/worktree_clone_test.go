package local

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// cloneRepo is includeRepo with a .worktreeclone as given (committed), and the caches the tests clone.
func cloneRepo(t *testing.T, gitignore, list string) string {
	t.Helper()
	repo := includeRepo(t, gitignore, "")
	if list != "" {
		includeWrite(t, repo, worktreeCloneFile, list)
		runPullGit(t, repo, "add", "--", worktreeCloneFile)
		runPullGit(t, repo, "commit", "-m", "clone list")
	}
	return repo
}

// fakeClone replaces cloneEntry with a plain recursive copy that keeps links as links, recording each call, so the
// rules around the clone run the same on every system.
func fakeClone(t *testing.T) *[]string {
	t.Helper()
	var calls []string
	old := cloneEntry
	cloneEntry = func(ctx context.Context, srcDir, destDir, name string) error {
		calls = append(calls, name)
		return exec.CommandContext(ctx, "cp", "-RP", filepath.Join(srcDir, name), filepath.Join(destDir, name)).Run()
	}
	t.Cleanup(func() { cloneEntry = old })
	return &calls
}

func TestParseCloneList(t *testing.T) {
	list := strings.Join([]string{
		"# caches", "", ".venv", "/web/node_modules/", "target", "target", "packages/*/node_modules",
		"../outside", "a/../../b", ".git", "sub/.GIT/hooks", "**/node_modules", `win\path`, "!negated", "bad[", "./x",
	}, "\n")
	got, bad := parseCloneList(list)
	want := []string{".venv", "web/node_modules", "target", "packages/*/node_modules"}
	if !slices.Equal(got, want) {
		t.Errorf("patterns = %q, want %q", got, want)
	}
	if bad != 9 {
		t.Errorf("refused %d lines, want 9", bad)
	}
}

// The entries the list names are cloned when git ignores them on both sides, at any listed depth and through a
// one-component glob; links inside a cloned tree stay links; what is not named stays behind.
func TestCloneWorktreeCachesClonesIgnoredEntries(t *testing.T) {
	calls := fakeClone(t)
	repo := cloneRepo(t, "node_modules/\n.venv\ntarget/\nother/\n", ".venv\nnode_modules\npackages/*/node_modules\ntarget\n")
	includeWrite(t, repo, "node_modules/left-pad/index.js", "module.exports = 1\n")
	if err := os.MkdirAll(filepath.Join(repo, "node_modules/.bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../left-pad/index.js", filepath.Join(repo, "node_modules/.bin/left-pad")); err != nil {
		t.Fatal(err)
	}
	includeWrite(t, repo, ".venv/pyvenv.cfg", "home = /usr/bin\n")
	includeWrite(t, repo, "packages/a/node_modules/x.js", "a\n")
	includeWrite(t, repo, "packages/b/node_modules/y.js", "b\n")
	includeWrite(t, repo, "target/debug/app", "bin\n")
	includeWrite(t, repo, "target/debug/.cargo-lock", "")
	includeWrite(t, repo, "other/big.bin", "not listed\n")
	dest := includeWorktree(t, repo, "feature")

	rep, err := cloneWorktreeCaches(context.Background(), repo, dest)
	if err != nil {
		t.Fatal(err)
	}
	if rep.cloned != 5 || rep.skipped != 0 || rep.kept != 0 || rep.locks != 1 {
		t.Errorf("report = %+v, want 5 cloned and 1 lock removed", rep)
	}
	for name, want := range map[string]string{
		"node_modules/left-pad/index.js": "module.exports = 1\n", ".venv/pyvenv.cfg": "home = /usr/bin\n",
		"packages/a/node_modules/x.js": "a\n", "packages/b/node_modules/y.js": "b\n", "target/debug/app": "bin\n",
	} {
		if got := includeRead(dest, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if fi, err := os.Lstat(filepath.Join(dest, "node_modules/.bin/left-pad")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link inside node_modules is not a link in the clone: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "target/debug/.cargo-lock")); !os.IsNotExist(err) {
		t.Errorf("the build lock came along: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(repo, "target/debug/.cargo-lock")); err != nil {
		t.Errorf("the main checkout's lock was touched: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "other")); !os.IsNotExist(err) {
		t.Errorf("an unlisted folder came along: %v", err)
	}
	if out := runPullGit(t, dest, "status", "--porcelain", "--untracked-files=all"); out != "" {
		t.Errorf("the clones show as changes: %q", out)
	}
	slices.Sort(*calls)
	if want := []string{".venv", "node_modules", "node_modules", "node_modules", "target"}; !slices.Equal(*calls, want) {
		t.Errorf("cloned %q, want %q", *calls, want)
	}
}

// Nothing tracked, unignored, or ignored only on the main checkout's branch is cloned; what the checkout has is kept.
func TestCloneWorktreeCachesRefusals(t *testing.T) {
	calls := fakeClone(t)
	repo := cloneRepo(t, "vendor/\ncache/\nkept/\n", "vendor\nsrc\ncache\nkept\nmissing\n")
	includeWrite(t, repo, "vendor/tracked.go", "package vendor\n")
	runPullGit(t, repo, "add", "-f", "--", "vendor/tracked.go")
	runPullGit(t, repo, "commit", "-m", "vendor one file")
	includeWrite(t, repo, "vendor/extra.go", "package vendor\n")
	includeWrite(t, repo, "src/gen.go", "package src\n") // not ignored at all
	includeWrite(t, repo, "kept/a", "main\n")
	// An older branch that does not ignore cache/: a clone there would show as a change.
	base := strings.TrimSpace(runPullGit(t, repo, "rev-list", "--max-parents=0", "HEAD"))
	includeWrite(t, repo, "cache/blob", "x\n")
	dest := includeWorktree(t, repo, "older", base)
	includeWrite(t, dest, ".gitignore", "vendor/\nkept/\n")
	includeWrite(t, dest, "kept/a", "worktree's own\n")

	rep, err := cloneWorktreeCaches(context.Background(), repo, dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Errorf("cloned %q, want nothing", *calls)
	}
	if rep.cloned != 0 || rep.kept != 1 || rep.skipped != 3 {
		t.Errorf("report = %+v, want 1 kept and 3 left out", rep)
	}
	if got := includeRead(dest, "kept/a"); got != "worktree's own\n" {
		t.Errorf("an existing file was replaced: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(dest, "vendor/extra.go")); !os.IsNotExist(err) {
		t.Errorf("a folder with tracked files was cloned: %v", err)
	}
}

// Links on the way, on either side, are never followed: a listed entry that is a link, one under a linked folder, and
// a destination folder that is a link are left out.
func TestCloneWorktreeCachesRefusesLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	calls := fakeClone(t)
	outside := resolved(t, t.TempDir())
	includeWrite(t, outside, "secret/key", "k\n")
	repo := cloneRepo(t, "node_modules\nlinked/\nweb/node_modules/\n", "node_modules\nlinked/cache\nweb/node_modules\n")
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(repo, "node_modules")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "linked")); err != nil {
		t.Fatal(err)
	}
	includeWrite(t, outside, "cache/c", "c\n")
	includeWrite(t, repo, "web/node_modules/m.js", "m\n")
	dest := includeWorktree(t, repo, "links")
	if err := os.Symlink(outside, filepath.Join(dest, "web")); err != nil {
		t.Fatal(err)
	}

	rep, err := cloneWorktreeCaches(context.Background(), repo, dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 || rep.cloned != 0 {
		t.Errorf("cloned %q (%+v), want nothing", *calls, rep)
	}
	if _, err := os.Lstat(filepath.Join(outside, "node_modules")); !os.IsNotExist(err) {
		t.Errorf("something was written outside the checkout: %v", err)
	}
}

// A file system that cannot clone leaves the entry out, with nothing half made, and says so.
func TestCloneWorktreeCachesUnsupportedSkips(t *testing.T) {
	old := cloneEntry
	cloneEntry = func(context.Context, string, string, string) error { return errCloneUnsupported }
	t.Cleanup(func() { cloneEntry = old })
	repo := cloneRepo(t, "deep/\n", "deep/a/node_modules\n")
	includeWrite(t, repo, "deep/a/node_modules/x", "x\n")
	dest := includeWorktree(t, repo, "nocow")

	rep, err := cloneWorktreeCaches(context.Background(), repo, dest)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.unsupported || rep.skipped != 1 || rep.cloned != 0 {
		t.Errorf("report = %+v, want 1 left out as unsupported", rep)
	}
	if _, err := os.Lstat(filepath.Join(dest, "deep/a/node_modules")); !os.IsNotExist(err) {
		t.Errorf("an unsupported clone left something: %v", err)
	}
}

// No list, the checkout itself, another repository, and the entry limit.
func TestCloneWorktreeCachesBounds(t *testing.T) {
	calls := fakeClone(t)
	plain := cloneRepo(t, "node_modules/\n", "")
	includeWrite(t, plain, "node_modules/x", "x\n")
	if rep, err := cloneWorktreeCaches(context.Background(), plain, includeWorktree(t, plain, "nolist")); err != nil || rep != (worktreeCloneReport{}) {
		t.Errorf("no list: %+v %v", rep, err)
	}

	repo := cloneRepo(t, "c*/\n", "c*\n")
	for _, d := range []string{"c1", "c2", "c3"} {
		includeWrite(t, repo, d+"/f", d)
	}
	if rep, err := cloneWorktreeCaches(context.Background(), repo, repo); err != nil || rep != (worktreeCloneReport{}) {
		t.Errorf("the checkout itself: %+v %v", rep, err)
	}
	other := cloneRepo(t, "c*/\n", "")
	if _, err := cloneWorktreeCaches(context.Background(), repo, other); err == nil {
		t.Error("another repository was accepted")
	}

	old := worktreeCloneMaxEntries
	worktreeCloneMaxEntries = 2
	t.Cleanup(func() { worktreeCloneMaxEntries = old })
	rep, err := cloneWorktreeCaches(context.Background(), repo, includeWorktree(t, repo, "limited"))
	if err != nil {
		t.Fatal(err)
	}
	if rep.cloned != 2 || rep.skipped != 1 || !slices.Equal(*calls, []string{"c1", "c2"}) {
		t.Errorf("limit: %+v %q, want c1 and c2 cloned and the rest counted", rep, *calls)
	}
}

func TestCloneLockName(t *testing.T) {
	for name, want := range map[string]bool{
		".cargo-lock": true, ".lock": true, "LOCK": true, "index.lock": true, "gc.properties.lck": true, "server.pid": true,
		"yarn.lock": false, "Cargo.lock": false, "lock.js": false, "pidfile.txt": false, "README": false,
	} {
		if got := cloneLockName(name); got != want {
			t.Errorf("cloneLockName(%q) = %v, want %v", name, got, want)
		}
	}
}

// The real clone of this system: on macOS a clonefile of a temporary folder (APFS); on Linux a reflink when the
// temporary folder's file system has them. Elsewhere, or without clones, the entry is left out.
func TestCloneWorktreeCachesPlatform(t *testing.T) {
	repo := cloneRepo(t, ".venv/\n", ".venv\n")
	includeWrite(t, repo, ".venv/lib/site.py", strings.Repeat("x", 1<<16))
	includeWrite(t, repo, ".venv/run.pid", "42\n")
	dest := includeWorktree(t, repo, "platform")

	rep, err := cloneWorktreeCaches(context.Background(), repo, dest)
	if err != nil {
		t.Fatal(err)
	}
	if rep.unsupported {
		if _, err := os.Lstat(filepath.Join(dest, ".venv")); !os.IsNotExist(err) {
			t.Errorf("an unsupported clone left something: %v", err)
		}
		if runtime.GOOS == "darwin" {
			t.Fatalf("clonefile refused a temporary folder on macOS: %+v", rep)
		}
		t.Skipf("no copy-on-write clones on this %s file system", runtime.GOOS)
	}
	if rep.cloned != 1 || rep.locks != 1 {
		t.Errorf("report = %+v, want 1 cloned, 1 lock removed", rep)
	}
	if got := includeRead(dest, ".venv/lib/site.py"); len(got) != 1<<16 {
		t.Errorf("the cloned file has %d bytes", len(got))
	}
	if _, err := os.Lstat(filepath.Join(dest, ".venv/run.pid")); !os.IsNotExist(err) {
		t.Errorf("the pid file came along: %v", err)
	}
	// Copy-on-write: writing the clone leaves the source as it was.
	includeWrite(t, dest, ".venv/lib/site.py", "changed\n")
	if got := includeRead(repo, ".venv/lib/site.py"); len(got) != 1<<16 {
		t.Errorf("writing the clone changed the source")
	}
}

// Every way a worktree is made goes through CopyLocalFiles, which clones before it copies: a file the list of
// .worktreeinclude names inside a cloned folder is the clone's.
func TestCopyLocalFilesClonesBeforeIncludes(t *testing.T) {
	calls := fakeClone(t)
	repo := cloneRepo(t, ".env\nnode_modules/\n", "node_modules\n")
	includeWrite(t, repo, WorktreeIncludeFile, ".env\nnode_modules/conf.json\n")
	runPullGit(t, repo, "add", "--", WorktreeIncludeFile)
	runPullGit(t, repo, "commit", "-m", "include")
	includeWrite(t, repo, ".env", "TOKEN=x\n")
	includeWrite(t, repo, "node_modules/conf.json", "{}\n")
	dest := includeWorktree(t, repo, "both")
	n := testService(&Service{})
	n.CopyLocalFiles(context.Background(), repo, dest)
	if !slices.Equal(*calls, []string{"node_modules"}) {
		t.Errorf("cloned %q", *calls)
	}
	if includeRead(dest, ".env") != "TOKEN=x\n" || includeRead(dest, "node_modules/conf.json") != "{}\n" {
		t.Error("the local files did not all arrive")
	}
}
