package localpath

import (
	"os"
	"path/filepath"
	"testing"
)

// workspaceCaseInsensitive reports whether dir's volume opens a name under any
// letter case, as APFS and NTFS do by default.
func TestWorkspaceDiskCaseMemoLifetime(t *testing.T) {
	dir := t.TempDir()
	workspace := filepath.Join(dir, "Workspace")
	mkdir(t, filepath.Join(workspace, "Project"))
	path := filepath.Join(workspace, "project")
	missing := filepath.Join(dir, "Missing", "Tail")
	pass := new(DiskNames)
	before := DiskCaseIn(path, pass)
	DiskCaseIn(missing, pass)

	// Replace the directory with a symlink so the new walk stops at Workspace.
	moved := filepath.Join(dir, "Moved")
	if err := os.Rename(workspace, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, workspace); err != nil {
		t.Skip(err)
	}
	mkdir(t, missing)

	next := new(DiskNames)
	if got := DiskCaseIn(path, pass); got != before {
		t.Errorf("same pass returned %q after the swap, want %q", got, before)
	}
	if got, live := DiskCaseIn(path, next), DiskCase(path); got != path || live != path {
		t.Errorf("new pass = %q, without pass = %q, want %q", got, live, path)
	}
	// On a case-sensitive volume the path strings can be identical, but the lookup results differ.
	var noPass *DiskNames
	for _, tc := range []struct {
		part          string
		before, after storedName
	}{
		{"Workspace", storedName{name: "Workspace", exists: true}, storedName{name: "Workspace", symlink: true, exists: true}},
		{"Missing", storedName{}, storedName{name: "Missing", exists: true}},
	} {
		if got := pass.storedName(dir, tc.part); got != tc.before {
			t.Errorf("%q in same pass = %+v, want %+v", tc.part, got, tc.before)
		}
		if got, live := next.storedName(dir, tc.part), noPass.storedName(dir, tc.part); got != tc.after || live != tc.after {
			t.Errorf("%q in new pass = %+v, without pass = %+v, want %+v", tc.part, got, live, tc.after)
		}
	}
}

func TestWorkspaceDiskCaseMemoKeysUseStoredParent(t *testing.T) {
	dir := t.TempDir()
	exact := mkdir(t, filepath.Join(dir, "Workspace", "Project"))
	pass := new(DiskNames)
	// Seed the parent's case correction so this also exercises the rewritten prefix on case-sensitive volumes.
	pass.storedNames = map[storedNameKey]storedName{
		{dir, "workspace"}: {name: "Workspace", exists: true},
	}
	typed := filepath.Join(dir, "workspace", "Project")
	if got := DiskCaseIn(typed, pass); got != exact {
		t.Fatalf("DiskCaseIn(%q) = %q, want %q", typed, got, exact)
	}
	key := storedNameKey{filepath.Dir(exact), "Project"}
	if got := pass.storedNames[key]; got != (storedName{name: "Project", exists: true}) {
		t.Fatalf("stored parent lookup %+v = %+v, want the existing Project directory", key, got)
	}
}

func mkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}
	return path
}
