package managedworkspace

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

// DirSlash returns a keyed folder with forward slashes and no trailing slash
// ("/" itself becomes "").
func DirSlash(dir string) string {
	return strings.TrimRight(strings.ReplaceAll(dir, `\`, "/"), "/")
}

// DirUnder reports whether slashed folder dir lies strictly inside slashed folder parent.
func DirUnder(dir, parent string) bool {
	return strings.HasPrefix(dir, parent+"/")
}

// HomeDirKey returns proto.NodeKey(dir) with paths under real (the resolved home)
// folded under home; returns proto.NodeKey(dir) alone when either home is unknown,
// they are identical, or they use different path flavors.
func HomeDirKey(dir, home, real string) string {
	dir = proto.NodeKey(dir)
	if !proto.NodeAbs(home) || !proto.NodeAbs(real) || proto.WindowsPath(home) != proto.WindowsPath(real) {
		return dir
	}
	home, real = proto.NodeKey(home), proto.NodeKey(real)
	sep := "/"
	if proto.WindowsPath(real) {
		sep = `\`
	}
	under := strings.TrimSuffix(real, sep) + sep
	if home == real || strings.HasPrefix(home, under) {
		return dir
	}
	if dir == real {
		return home
	}
	if rest, ok := strings.CutPrefix(dir, under); ok {
		return strings.TrimSuffix(home, sep) + sep + rest
	}
	return dir
}

// WorkspaceBaseDir resolves the effective workspace base directory on a machine
// whose home directory is home (default "{home}/workspace"). Returns "" when
// the rule cannot be expanded to an absolute path.
func WorkspaceBaseDir(rules workspacenaming.Rules, home string) string {
	eff, _ := workspacenaming.Effective(rules, workspacenaming.Rules{})
	base := strings.TrimSpace(eff.BaseDirectory)
	if base == "" {
		return ""
	}
	base = expandHomePrefix(base, home)
	if strings.Contains(base, "{home}") {
		if !proto.NodeAbs(home) {
			return ""
		}
		h := strings.TrimRight(home, `/\`)
		if proto.WindowsPath(home) {
			base = strings.ReplaceAll(strings.ReplaceAll(base, "{home}", h), "/", `\`)
		} else {
			base = strings.ReplaceAll(base, "{home}", h)
		}
	}
	if strings.ContainsAny(base, "{}") || !proto.NodeAbs(base) {
		return ""
	}
	return proto.NodeClean(base)
}

func expandHomePrefix(path, home string) string {
	if !proto.NodeAbs(home) {
		return path
	}
	h := strings.TrimRight(home, `/\`)
	switch {
	case path == "~":
		return h
	case strings.HasPrefix(path, "~/"):
		rest := strings.TrimPrefix(path, "~/")
		if proto.WindowsPath(home) {
			return h + `\` + strings.ReplaceAll(rest, "/", `\`)
		}
		return h + "/" + rest
	default:
		return path
	}
}

// DirScope builds the path comparison key and container predicate for a machine.
// Containers (filesystem root, home and its ancestors, and the configured
// managed workspace base directory) hold separate projects/worktrees rather than
// being a single checkout, so an agent in a container does not lock descendant
// workspaces, while an exact same-directory conflict is still blocked.
func DirScope(rules workspacenaming.Rules, home, homeReal string) (key func(string) string, container func(string) bool) {
	key = func(dir string) string { return HomeDirKey(dir, home, homeReal) }
	homeKey := ""
	if proto.NodeAbs(home) {
		homeKey = DirSlash(key(home))
	}
	baseKey := ""
	if base := WorkspaceBaseDir(rules, home); base != "" {
		baseKey = DirSlash(key(base))
	}
	return key, func(dir string) bool {
		dir = DirSlash(dir)
		if !strings.Contains(dir, "/") {
			return true
		}
		if homeKey != "" && (dir == homeKey || DirUnder(homeKey, dir)) {
			return true
		}
		return baseKey != "" && dir == baseKey
	}
}

// DirsOverlap reports whether keyed folders a and b represent one workspace for
// occupancy: the same folder, or one inside the other unless the outer folder is
// a container (DirScope). Siblings never overlap.
func DirsOverlap(a, b string, container func(string) bool) bool {
	a, b = DirSlash(a), DirSlash(b)
	switch {
	case a == "" || b == "":
		return false
	case a == b:
		return true
	case DirUnder(a, b):
		return !container(b)
	case DirUnder(b, a):
		return !container(a)
	}
	return false
}

// DirsOverlapIsolatedWorktree reports whether an active task running in keyed
// directory occupant conflicts with an isolated task worktree at worktreeRoot.
// Only the same worktree or a directory inside it conflicts; a plain ancestor
// directory (such as a workspace base folder) never locks descendant worktrees.
func DirsOverlapIsolatedWorktree(occupant, worktreeRoot string) bool {
	occupant, worktreeRoot = DirSlash(occupant), DirSlash(worktreeRoot)
	if occupant == "" || worktreeRoot == "" {
		return false
	}
	return occupant == worktreeRoot || DirUnder(occupant, worktreeRoot)
}

// BaseDirDispatchWarning returns an advisory warning when a task is dispatched
// directly in the machine's managed workspace base directory itself.
func BaseDirDispatchWarning(rules workspacenaming.Rules, home, homeReal, targetDir, title string) string {
	targetDir = strings.TrimSpace(targetDir)
	if targetDir == "" {
		return ""
	}
	base := WorkspaceBaseDir(rules, home)
	if base == "" {
		return ""
	}
	expanded := expandHomePrefix(targetDir, home)
	if DirSlash(HomeDirKey(expanded, home, homeReal)) != DirSlash(HomeDirKey(base, home, homeReal)) {
		return ""
	}
	return fmt.Sprintf("Warning: task %q targets the managed workspace base directory (%s), which holds task worktrees rather than a single repository checkout. Prefer a repository directory or workspace \"scratch\".", title, targetDir)
}

// BareWorktreeInUse finds the worktree_in_use failure in err when nothing in err says who holds the workspace: the
// failure has no reason, and no wrapper put words after its code. Only such a failure is reworded with
// WorktreeInUseReason or WorktreeInUseFallbackReason. The sentence a refused release gets from ReleaseStoppedUses
// (launch_owner: the Agent, the operation and the path to check) does say it, so it reaches the user as written.
func BareWorktreeInUse(err error) (*taskworkspace.Problem, bool) {
	var problem *taskworkspace.Problem
	if !errors.As(err, &problem) || problem.Code != "worktree_in_use" || strings.TrimSpace(problem.Reason) != "" ||
		!strings.HasSuffix(err.Error(), problem.Error()) {
		return nil, false
	}
	return problem, true
}

// WorktreeInUseReason formats the localized human detail for a worktree_in_use
// admission failure naming the occupying task, path, and recovery options.
func WorktreeInUseReason(lang i18n.Lang, ownerID, ownerTitle, machine, path, ownerPath string) string {
	args := i18n.Args{
		"id":      ownerID,
		"title":   ownerTitle,
		"machine": machine,
		"path":    path,
	}
	if ownerPath != "" && DirSlash(proto.NodeKey(ownerPath)) != DirSlash(proto.NodeKey(path)) {
		args["owner_path"] = ownerPath
		return i18n.T(lang, "assistant-tasks_workspace.worktree_in_use_task_at", args)
	}
	return i18n.T(lang, "assistant-tasks_workspace.worktree_in_use_task", args)
}

// WorktreeInUseFallbackReason formats a localized human detail when a
// worktree_in_use failure arrives without a specific reason.
func WorktreeInUseFallbackReason(lang i18n.Lang, machine, path string) string {
	if path != "" {
		return i18n.T(lang, "assistant-tasks_workspace.worktree_in_use_path", i18n.Args{
			"machine": machine,
			"path":    path,
		})
	}
	return i18n.T(lang, "rpc-errors.worktree_in_use")
}
