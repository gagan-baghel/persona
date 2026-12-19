package managedworkspace

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

func TestHomeDirKey(t *testing.T) {
	for _, c := range []struct{ dir, home, real, want string }{
		{"/data/home/me/src", "/home/me", "/data/home/me", "/home/me/src"},
		{"/data/home/me/", "/home/me", "/data/home/me", "/home/me"},
		{"/home/me/src/", "/home/me", "/data/home/me", "/home/me/src"},
		{"/data/home/meow/src", "/home/me", "/data/home/me", "/data/home/meow/src"},
		{"/data/home/me/src", "/home/me", "", "/data/home/me/src"},
		{"/data/home/me/src", "", "/data/home/me", "/data/home/me/src"},
		{`d:/profiles/me/trees/x`, `C:\Users\me`, `D:\Profiles\me`, `C:\USERS\ME\TREES\X`},
		{`C:\Users\me\trees\x\`, `C:\Users\me`, `D:\Profiles\me`, `C:\USERS\ME\TREES\X`},
		{`D:\Profiles\me\x`, "/home/me", `D:\Profiles\me`, `D:\PROFILES\ME\X`},
	} {
		if got := HomeDirKey(c.dir, c.home, c.real); got != c.want {
			t.Errorf("HomeDirKey(%q, %q, %q) = %q, want %q", c.dir, c.home, c.real, got, c.want)
		}
	}
}

func TestDirsOverlapAndDirScope(t *testing.T) {
	key, container := DirScope(workspacenaming.Rules{}, "/home/me", "/data/home/me")
	for _, tc := range []struct {
		name string
		a, b string
		want bool
	}{
		{"same project", "/code/app", "/code/app", true},
		{"trailing slash", "/code/app", "/code/app/", true},
		{"child in project", "/code/app/sub", "/code/app", true},
		{"parent of project", "/code/app", "/code/app/sub", true},
		{"prefix sibling", "/code/app", "/code/application", false},
		{"sibling", "/code/app", "/code/other", false},
		{"home container", "/home/me/code", "/home/me", false},
		{"home exact", "/home/me", "/home/me", true},
		{"root container", "/code", "/", false},
		{"default base dir does not lock worktree", "/home/me/workspace", "/home/me/workspace/task-todo1", false},
		{"worktree does not lock base dir", "/home/me/workspace/task-todo1", "/home/me/workspace", false},
		{"linked home base dir does not lock worktree", "/data/home/me/workspace", "/home/me/workspace/task-todo1", false},
		{"base dir exact conflict still overlaps", "/home/me/workspace", "/home/me/workspace", true},
		{"same worktree still overlaps", "/home/me/workspace/task-todo1", "/home/me/workspace/task-todo1", true},
		{"subdir in same worktree still overlaps", "/home/me/workspace/task-todo1/web", "/home/me/workspace/task-todo1", true},
		{"sibling worktrees do not overlap", "/home/me/workspace/task-todo1", "/home/me/workspace/task-todo2", false},
		{"real project under home still overlaps", "/home/me/code", "/home/me/code/app", true},
		{"empty path", "", "/code", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := DirsOverlap(key(tc.a), key(tc.b), container); got != tc.want {
				t.Errorf("DirsOverlap(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}

	customKey, customContainer := DirScope(workspacenaming.Rules{BaseDirectory: "/srv/task-trees"}, "/home/me", "")
	if DirsOverlap(customKey("/srv/task-trees"), customKey("/srv/task-trees/task-1"), customContainer) {
		t.Error("custom base directory should act as a container and not lock descendant task worktrees")
	}
	if !DirsOverlap(customKey("/srv/task-trees/task-1"), customKey("/srv/task-trees/task-1/sub"), customContainer) {
		t.Error("nested directories inside a task worktree must still overlap")
	}

	winKey, winContainer := DirScope(workspacenaming.Rules{}, `C:\Users\me`, "")
	if DirsOverlap(winKey(`C:\Users\me\workspace`), winKey(`c:\users\me\workspace\task-1`), winContainer) {
		t.Error("Windows workspace base directory should not lock descendant task worktrees")
	}
	if !DirsOverlap(winKey(`C:\code\app`), winKey(`c:\code\app\sub`), winContainer) {
		t.Error("Windows nested project folders must still overlap")
	}
}

func TestDirsOverlapIsolatedWorktree(t *testing.T) {
	for _, tc := range []struct {
		name               string
		occupant, worktree string
		want               bool
	}{
		{"plain base dir ancestor never locks worktree", "/home/me/workspace", "/home/me/workspace/task-b", false},
		{"arbitrary parent dir never locks worktree", "/srv/custom/parent", "/srv/custom/parent/2026/task-b", false},
		{"same worktree conflicts", "/home/me/workspace/task-b", "/home/me/workspace/task-b", true},
		{"child inside same worktree conflicts", "/home/me/workspace/task-b/server", "/home/me/workspace/task-b", true},
		{"sibling worktree never conflicts", "/home/me/workspace/task-a", "/home/me/workspace/task-b", false},
		{"prefix lookalike never conflicts", "/home/me/workspace/task-b-2", "/home/me/workspace/task-b", false},
		{"empty never conflicts", "", "/home/me/workspace/task-b", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := DirsOverlapIsolatedWorktree(tc.occupant, tc.worktree); got != tc.want {
				t.Errorf("DirsOverlapIsolatedWorktree(%q, %q) = %v, want %v", tc.occupant, tc.worktree, got, tc.want)
			}
		})
	}
}

func TestBaseDirDispatchWarning(t *testing.T) {
	rules := workspacenaming.Rules{}
	for _, target := range []string{"/home/me/workspace", "/home/me/workspace/", "~/workspace", "/data/home/me/workspace"} {
		warn := BaseDirDispatchWarning(rules, "/home/me", "/data/home/me", target, "Check builds")
		if warn == "" || !strings.Contains(warn, "workspace base directory") {
			t.Errorf("target %q: expected base directory warning, got %q", target, warn)
		}
	}
	for _, target := range []string{"/home/me/workspace/task-1", "/home/me/code/app", "/home/me", ""} {
		if warn := BaseDirDispatchWarning(rules, "/home/me", "/data/home/me", target, "Check builds"); warn != "" {
			t.Errorf("target %q: unexpected warning %q", target, warn)
		}
	}
	custom := workspacenaming.Rules{BaseDirectory: "/mnt/worktrees"}
	if warn := BaseDirDispatchWarning(custom, "/home/me", "", "/mnt/worktrees", "Task A"); warn == "" {
		t.Error("expected warning for custom base directory")
	}
}

func TestWorktreeInUseReason(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		same := WorktreeInUseReason(lang, "todo_occ", "Build release", "box", "/home/me/workspace/task-b", "/home/me/workspace/task-b")
		for _, want := range []string{"todo_occ", "Build release", "box", "/home/me/workspace/task-b"} {
			if !strings.Contains(same, want) {
				t.Errorf("lang %s same-path reason %q missing %q", lang, same, want)
			}
		}
		nested := WorktreeInUseReason(lang, "todo_occ", "Build release", "box", "/home/me/workspace/task-b", "/home/me/workspace/task-b/sub")
		if !strings.Contains(nested, "/home/me/workspace/task-b/sub") {
			t.Errorf("lang %s nested reason %q missing owner path", lang, nested)
		}
		fb := WorktreeInUseFallbackReason(lang, "box", "/home/me/workspace/task-b")
		if !strings.Contains(fb, "box") || !strings.Contains(fb, "/home/me/workspace/task-b") {
			t.Errorf("lang %s fallback %q missing machine or path", lang, fb)
		}
	}
}

// A refused release's owner sentence comes after the code and must reach the user; only a bare failure is reworded.
func TestBareWorktreeInUse(t *testing.T) {
	bare := taskworkspace.Failure("worktree_in_use", "release", "op_1", "", "")
	owner := "Agent box/previous-agent still holds the workspace (operation op_1, path /home/me/workspace/task-b)"
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"bare", bare, true},
		{"prefixed", fmt.Errorf("start: %w", bare), true},
		{"launch owner after the code", fmt.Errorf("%w: %s", bare, owner), false},
		{"reason", taskworkspace.FailureReason("worktree_in_use", "release", "op_1", "", "", errors.New("agent a1 holds it")), false},
		{"other code", taskworkspace.Failure("worktree_dirty", "inspect", "op_1", "", ""), false},
		{"words only", errors.New("task_workspace_worktree_in_use"), false},
		{"nil", nil, false},
	} {
		if p, got := BareWorktreeInUse(c.err); got != c.want || got != (p != nil) {
			t.Errorf("%s: BareWorktreeInUse(%v) = %v, %v; want %v", c.name, c.err, p, got, c.want)
		}
	}
}
