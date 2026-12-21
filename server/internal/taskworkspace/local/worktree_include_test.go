package local

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// includeRepo is a repository with one commit (app.txt, .gitignore and .worktreeinclude as given) and git configured
// for the test only.
func includeRepo(t *testing.T, gitignore, include string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Sample Dev")
	t.Setenv("GIT_AUTHOR_EMAIL", "dev@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Sample Dev")
	t.Setenv("GIT_COMMITTER_EMAIL", "dev@example.com")
	repo := resolved(t, t.TempDir())
	runPullGit(t, repo, "init", "--initial-branch=main")
	includeWrite(t, repo, "app.txt", "one\n")
	includeWrite(t, repo, ".gitignore", gitignore)
	files := []string{"app.txt", ".gitignore"}
	if include != "" {
		includeWrite(t, repo, WorktreeIncludeFile, include)
		files = append(files, WorktreeIncludeFile)
	}
	runPullGit(t, repo, append([]string{"add", "--"}, files...)...)
	runPullGit(t, repo, "commit", "-m", "first")
	return repo
}

func includeWrite(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func includeRead(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

// includeWorktree is a new linked worktree of repo on a new branch, nothing copied yet.
func includeWorktree(t *testing.T, repo, branch string, from ...string) string {
	t.Helper()
	dest := filepath.Join(resolved(t, t.TempDir()), "wt")
	runPullGit(t, repo, append([]string{"worktree", "add", "-b", branch, "--", dest}, from...)...)
	return dest
}

// The files .worktreeinclude names come along when Git ignores them, at any depth and under ignored folders, with
// their permissions; a tracked file, a file Git does not ignore, a negated one and one not named do not (#20492).
func TestWorktreeIncludeCopiesTheIgnoredFilesItNames(t *testing.T) {
	repo := includeRepo(t, ".env\n.env.*\nbuild/\nconfig/secrets.json\nnode_modules/\nscratch/\n",
		"# local settings\n.env\n.env.*\n!.env.sample\nconfig/secrets.json\nconfig/app.json\nuntracked.txt\nbuild/\n")
	includeWrite(t, repo, "config/app.json", "{}\n")
	runPullGit(t, repo, "add", "config/app.json")
	runPullGit(t, repo, "commit", "-m", "config")
	includeWrite(t, repo, ".env", "TOKEN=1\n")
	includeWrite(t, repo, ".env.local", "LOCAL=1\n")
	includeWrite(t, repo, ".env.sample", "SAMPLE=1\n")
	includeWrite(t, repo, "config/secrets.json", "{\"k\":1}\n")
	includeWrite(t, repo, "config/app.json", "{\"edited\":true}\n") // tracked, changed in the main checkout
	includeWrite(t, repo, "untracked.txt", "seen by git\n")
	includeWrite(t, repo, "build/out/deep/a.bin", "bin")
	includeWrite(t, repo, "node_modules/pkg/.env", "PKG=1\n")
	includeWrite(t, repo, "scratch/notes.txt", "not named\n")
	if err := os.Chmod(filepath.Join(repo, "build", "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	linked := includeWorktree(t, repo, "feature")

	// made from a linked worktree, the files still come from the main checkout
	if got := worktreeIncludeSource(t.Context(), linked); got != repo {
		t.Fatalf("source of a linked worktree = %q, want the main checkout %q", got, repo)
	}
	dest := includeWorktree(t, repo, "second")
	rep, err := copyWorktreeIncludes(t.Context(), worktreeIncludeSource(t.Context(), linked), dest)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		".env": "TOKEN=1\n", ".env.local": "LOCAL=1\n", "config/secrets.json": "{\"k\":1}\n",
		"build/out/deep/a.bin": "bin", "node_modules/pkg/.env": "PKG=1\n",
		".env.sample": "<missing>", "untracked.txt": "<missing>", "scratch/notes.txt": "<missing>",
		"config/app.json": "{}\n", // the branch's own, never the main checkout's
	}
	for name, body := range want {
		if got := includeRead(dest, name); got != body {
			t.Errorf("%s = %q, want %q", name, got, body)
		}
	}
	if rep.copied != 5 || rep.kept != 0 || rep.skipped != 0 || rep.bytes != int64(len("TOKEN=1\nLOCAL=1\n{\"k\":1}\nbinPKG=1\n")) {
		t.Errorf("report %+v", rep)
	}
	if fi, err := os.Stat(filepath.Join(dest, ".env")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf(".env mode %v %v", fi, err)
	}
	if fi, err := os.Stat(filepath.Join(dest, "build", "out")); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("build/out mode %v %v", fi, err)
	}
	// nothing the new checkout shows as a change: the copies are ignored there too
	if st := runPullGit(t, dest, "status", "--porcelain", "--untracked-files=all"); st != "" {
		t.Errorf("status after the copy: %q", st)
	}

	// a second run keeps what is there
	includeWrite(t, dest, ".env", "MINE=1\n")
	rep, err = copyWorktreeIncludes(t.Context(), repo, dest)
	if err != nil || rep.copied != 0 || rep.kept != 5 || includeRead(dest, ".env") != "MINE=1\n" {
		t.Errorf("again: %+v %v, .env %q", rep, err, includeRead(dest, ".env"))
	}
	// git still removes the checkout without --force: ignored files are no change
	runPullGit(t, repo, "worktree", "remove", "--", dest)
}

// No .worktreeinclude, or the checkout is the source itself: nothing happens.
func TestWorktreeIncludeWithoutAList(t *testing.T) {
	repo := includeRepo(t, ".env\n", "")
	includeWrite(t, repo, ".env", "TOKEN=1\n")
	dest := includeWorktree(t, repo, "feature")
	if rep, err := copyWorktreeIncludes(t.Context(), repo, dest); err != nil || rep != (worktreeIncludeReport{}) || includeRead(dest, ".env") != "<missing>" {
		t.Errorf("no list: %+v %v", rep, err)
	}
	includeWrite(t, repo, WorktreeIncludeFile, ".env\n")
	if rep, err := copyWorktreeIncludes(t.Context(), repo, repo); err != nil || rep != (worktreeIncludeReport{}) {
		t.Errorf("the source itself: %+v %v", rep, err)
	}
}

// A file the new checkout's branch does not ignore stays out, so it can never be committed there; a file the checkout
// already has is kept; the count and byte bounds leave the rest out and say so.
func TestWorktreeIncludeKeepsToTheNewCheckoutAndItsBounds(t *testing.T) {
	repo := includeRepo(t, "*.env\n", "*.env\n")
	dest := includeWorktree(t, repo, "feature")
	// the main checkout's working tree ignores more than the branch does
	includeWrite(t, repo, ".gitignore", "*.env\n*.secret\n")
	includeWrite(t, repo, WorktreeIncludeFile, "*.env\n*.secret\n")
	includeWrite(t, repo, "only-here.secret", "x\n")
	for _, name := range []string{"a.env", "b.env", "c.env", "d.env"} {
		includeWrite(t, repo, name, name+"\n")
	}
	includeWrite(t, dest, "a.env", "mine\n")
	old := worktreeIncludeMaxFiles
	worktreeIncludeMaxFiles = 2
	t.Cleanup(func() { worktreeIncludeMaxFiles = old })

	rep, err := copyWorktreeIncludes(t.Context(), repo, dest)
	if err != nil {
		t.Fatal(err)
	}
	if rep.copied != 2 || rep.kept != 1 || rep.skipped != 2 {
		t.Errorf("report %+v", rep)
	}
	got := map[string]string{}
	for _, name := range []string{"a.env", "b.env", "c.env", "d.env", "only-here.secret"} {
		got[name] = includeRead(dest, name)
	}
	if got["a.env"] != "mine\n" || got["b.env"] != "b.env\n" || got["c.env"] != "c.env\n" || got["d.env"] != "<missing>" || got["only-here.secret"] != "<missing>" {
		t.Errorf("files %v", got)
	}

	worktreeIncludeMaxFiles = old
	oldBytes := worktreeIncludeMaxBytes
	worktreeIncludeMaxBytes = 3
	t.Cleanup(func() { worktreeIncludeMaxBytes = oldBytes })
	if rep, err = copyWorktreeIncludes(t.Context(), repo, dest); err != nil || rep.copied != 0 || rep.skipped != 2 || includeRead(dest, "d.env") != "<missing>" {
		t.Errorf("over the byte budget: %+v %v", rep, err)
	}
}

// Nothing is copied through a symbolic link, out of the checkout, or into a checkout of another repository.
func TestWorktreeIncludeRefusesLinksAndEscapes(t *testing.T) {
	outside := resolved(t, t.TempDir())
	includeWrite(t, outside, "secret.txt", "outside\n")
	repo := includeRepo(t, "*.env\nlinkdir\nconf/\n", "*.env\nlinkdir/*\n../"+filepath.Base(outside)+"/secret.txt\n/../x.env\nconf/\n")

	// on branch trap, conf is a tracked link out of the repository; the main checkout has a real conf folder
	runPullGit(t, repo, "checkout", "-q", "-b", "trap")
	if err := os.Symlink(outside, filepath.Join(repo, "conf")); err != nil {
		t.Fatal(err)
	}
	runPullGit(t, repo, "add", "-f", "conf")
	runPullGit(t, repo, "commit", "-m", "link")
	runPullGit(t, repo, "checkout", "-q", "main")
	includeWrite(t, repo, "conf/local.env", "conf\n")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(repo, "linked.env")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "linkdir")); err != nil {
		t.Fatal(err)
	}
	includeWrite(t, repo, "real.env", "real\n")

	dest := filepath.Join(resolved(t, t.TempDir()), "wt")
	runPullGit(t, repo, "worktree", "add", "--", dest, "trap")
	rep, err := copyWorktreeIncludes(t.Context(), repo, dest)
	if err != nil {
		t.Fatal(err)
	}
	if includeRead(dest, "real.env") != "real\n" || rep.copied != 1 {
		t.Errorf("the plain file: %q, report %+v", includeRead(dest, "real.env"), rep)
	}
	if _, err := os.Lstat(filepath.Join(dest, "linked.env")); !os.IsNotExist(err) {
		t.Errorf("a linked file was copied: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(outside, "local.env")); !os.IsNotExist(err) {
		t.Errorf("written through the checkout's link out: %v", err)
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) != 1 {
		t.Errorf("outside now holds %v", entries)
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(dest), "x.env")); !os.IsNotExist(err) {
		t.Errorf("written above the checkout: %v", err)
	}

	// a list that is a link is no list
	linkRepo := includeRepo(t, "*.env\n", "")
	includeWrite(t, outside, "list", "*.env\n")
	if err := os.Symlink(filepath.Join(outside, "list"), filepath.Join(linkRepo, WorktreeIncludeFile)); err != nil {
		t.Fatal(err)
	}
	includeWrite(t, linkRepo, "a.env", "a\n")
	linkDest := includeWorktree(t, linkRepo, "feature")
	if _, err := copyWorktreeIncludes(t.Context(), linkRepo, linkDest); err == nil || includeRead(linkDest, "a.env") != "<missing>" {
		t.Errorf("a linked list: %v", err)
	}

	// a checkout of another repository, or no checkout at all
	other := includeRepo(t, "*.env\n", "")
	if _, err := copyWorktreeIncludes(t.Context(), repo, other); err == nil || includeRead(other, "real.env") != "<missing>" {
		t.Errorf("another repository: %v", err)
	}
	if _, err := copyWorktreeIncludes(t.Context(), repo, filepath.Join(outside, "nowhere")); err == nil {
		t.Error("a missing checkout: no error")
	}
}

// Names git would read as pathspec magic or globs (":x", "a*b", "[x]") are plain names here, on both sides.
func TestWorktreeIncludeOddNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("such names are not valid on Windows")
	}
	repo := includeRepo(t, "*.env\n", "*.env\n")
	names := []string{":magic.env", ":(top).env", "a*.env", "b?.env", "[x].env", "sub/:deep.env"}
	for _, name := range names {
		includeWrite(t, repo, name, name)
	}
	dest := includeWorktree(t, repo, "feature")
	rep, err := copyWorktreeIncludes(t.Context(), repo, dest)
	if err != nil || rep.copied != len(names) || rep.skipped != 0 {
		t.Fatalf("report %+v %v", rep, err)
	}
	for _, name := range names {
		if got := includeRead(dest, name); got != name {
			t.Errorf("%s = %q", name, got)
		}
	}
}

func TestIncludePathspecs(t *testing.T) {
	for _, c := range []struct {
		list string
		want []string
	}{
		{"config/secrets.json\n", []string{"config/secrets.json"}},
		{"# c\n\nconfig/secrets.json\n!config/x\nvendor/**/config.json\n/top.env\n.claude/skills/*.md\n", []string{"config/secrets.json", "vendor", "top.env", ".claude/skills"}},
		{"config/secrets.json\n.env\n", nil}, // a bare name: any depth
		{"secrets/\n", nil},                  // a folder name alone: any depth
		{"build/   \r\nlib/a.env\n", nil},    // the same, with trailing spaces and a CR
		{"**/x.env\n", nil},                  // starts with a wildcard
		{"../outside/x\n", nil},              // never a pathspec above the checkout
		{"a/./b\n", nil},                     // nor an odd one
		{"\\#hash/x\n", nil},                 // an escape
		{"conf/\\#x\n", []string{"conf"}},    // an escape further on: the folder before it
	} {
		got := includePathspecs(c.list)
		if !slices.Equal(got, c.want) || (got == nil) != (c.want == nil) {
			t.Errorf("includePathspecs(%q) = %#v, want %#v", c.list, got, c.want)
		}
	}
}

// Every way the node makes a worktree brings the local files along: an Agent's own (git), "New worktree…" through
// herdr, and a reviewer's copy.
