package managedworkspace

import (
	"path/filepath"
	"testing"
)

// Cleanup asks whether Git still registers a checkout whose directory is
// already gone. Git for Windows lists it with forward slashes; that listing
// must keep it registered rather than mark it removed (#21550).
func TestWorkspaceStillListedReadsGitSpellingOfMissingCheckout(t *testing.T) {
	base := t.TempDir()
	gone := filepath.Join(base, "workspace", "task-gone")
	other := filepath.Join(base, "workspace", "task-other")
	if !StillListed([]string{"branch refs/heads/persona/x", "worktree " + filepath.ToSlash(gone)}, gone) {
		t.Errorf("missing %s not listed in Git's spelling", gone)
	}
	if !StillListed([]string{"worktree " + gone}, gone) {
		t.Errorf("missing %s not listed in native spelling", gone)
	}
	if StillListed([]string{"worktree " + filepath.ToSlash(other), "worktree ", "worktree " + filepath.ToSlash(gone) + "-x"}, gone) {
		t.Error("another checkout or an empty entry listed as this one")
	}
}

// Git for Windows prints C:/… paths (rev-parse, worktree list); the node checks and compares them in native form
// (#32967): the path as Git printed it reads as the checkout itself, passes NoLinks and is Listed.
func TestGitPathReadsGitSpelling(t *testing.T) {
	dir := t.TempDir()
	for _, printed := range []string{dir, filepath.ToSlash(dir), filepath.ToSlash(dir) + "\n"} {
		if got := GitPath(printed); got != dir {
			t.Errorf("GitPath(%q) = %q, want %q", printed, got, dir)
		}
	}
	if got := GitPath(" \n"); got != "" {
		t.Errorf("GitPath of no output = %q", got)
	}
	if err := NoLinks(GitPath(filepath.ToSlash(dir))); err != nil {
		t.Errorf("NoLinks refused Git's spelling of %s: %v", dir, err)
	}
	if !Listed([]string{"branch refs/heads/task/x", "worktree " + filepath.ToSlash(dir)}, dir) {
		t.Errorf("%s not Listed in Git's spelling", dir)
	}
}
