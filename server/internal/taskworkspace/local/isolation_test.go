package local

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestLocalTaskWorkspaceGitIsolation(t *testing.T) {
	t.Setenv("GIT_ALLOW_PROTOCOL", "file:ext:https")
	t.Setenv("GIT_NO_LAZY_FETCH", "0")
	root := workspaceTemp(t)
	e := Executor{path: filepath.Join(root, "receipt.json")}
	e.journal.LocalGitIdentity = "local"
	cmd := e.workspaceGitCommand(t.Context(), root, "rev-list", "--objects", "HEAD")
	env := cmd.Environ()
	if !slices.Contains(env, "GIT_NO_LAZY_FETCH=1") || !slices.Contains(env, "GIT_ALLOW_PROTOCOL=") ||
		!slices.Contains(cmd.Args, "core.hooksPath="+filepath.Join(root, "hooks")) {
		t.Fatal("local Git must disable lazy fetch, all transports and repository hooks")
	}
}
