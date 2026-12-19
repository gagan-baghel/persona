package dispatchmatch

import (
	"path"
	"path/filepath"
	"slices"
	"strings"
)

func cleanScopePath(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	if strings.Contains(dir, "\\") && !strings.HasPrefix(dir, "/") {
		return strings.ToLower(filepath.Clean(dir))
	}
	return path.Clean(strings.ReplaceAll(dir, "\\", "/"))
}

func isScratchDir(dir string) bool {
	if dir == "" {
		return false
	}
	clean := strings.ReplaceAll(strings.TrimSpace(dir), "\\", "/")
	return strings.Contains(clean, "/scratch/todo_")
}

func SameOriginOrDirection(self, direction, origin, todoDirection string) bool {
	taskDir := strings.TrimSpace(direction)
	todoDir := strings.TrimSpace(todoDirection)
	if taskDir != "" && todoDir != "" {
		return taskDir == todoDir
	}
	if self != "" && origin == self {
		return true
	}
	if self != "" && todoDir != "" && todoDir == self {
		return true
	}
	if taskDir != "" && origin == taskDir {
		return true
	}
	return false
}

// Location carries one eligible Agent's workspace for scope comparison.
type Location struct{ machine, dir string }

func NewLocation(machine, dir string) Location { return Location{machine, dir} }

// EffectiveScopeMatches reports whether task and todo target the same effective workspace scope:
//   - Same resolved Git Repo when both sides have one
//   - Same Machine + Cwd when both target non-scratch folders
//   - Same Project + Direction/Origin (and Machine when set) when both use scratch workspaces or neither names a folder
//
// Cross-repo and cross-folder matches return false so they remain suspected rather than auto-dismissed. So does a
// host directory (hostDir: the home, "/", /tmp), where unrelated work starts: it is no folder scope, and a repository
// rooted at one (a home kept in Git) is no repository scope.
func EffectiveScopeMatches(machine, dir, repo, project, todoProject string, scratch, sameOrigin bool, agents []Location,
	isHost, sameMachine func(string, string) bool, cachedRepo func(string, string) string) bool {
	taskMachine := strings.TrimSpace(machine)
	taskDir := cleanScopePath(dir)
	taskScratch := scratch || isScratchDir(taskDir)
	taskHost := !taskScratch && taskDir != "" && isHost(taskMachine, taskDir)
	taskRepo := cleanScopePath(repo)
	if taskRepo == "" && !taskScratch && taskDir != "" {
		taskRepo = cleanScopePath(cachedRepo(taskMachine, taskDir))
	}
	if taskHost || taskRepo != "" && isHost(taskMachine, taskRepo) {
		taskRepo = ""
	}

	type machineDir struct {
		machine string
		dir     string
		host    bool
	}
	var todoRepos []string
	var todoDirs []machineDir
	var todoMachines []string
	todoHasScratch := false
	for _, a := range agents {
		m := strings.TrimSpace(a.machine)
		if m != "" {
			todoMachines = append(todoMachines, m)
		}
		d := cleanScopePath(a.dir)
		if d == "" {
			continue
		}
		if isScratchDir(d) {
			todoHasScratch = true
			continue
		}
		todoDirs = append(todoDirs, machineDir{machine: m, dir: d, host: isHost(m, d)})
		if r := cleanScopePath(cachedRepo(m, d)); r != "" && !isHost(m, r) {
			todoRepos = append(todoRepos, r)
		}
	}

	// 1. Resolved Git repository scope takes precedence when both sides know their repo.
	if taskRepo != "" && len(todoRepos) > 0 {
		return slices.Contains(todoRepos, taskRepo)
	}

	// 2. Both tasks run in per-todo scratch folders: match on project + direction/origin (+ machine if set).
	if taskScratch && todoHasScratch {
		if !strings.EqualFold(strings.TrimSpace(project), strings.TrimSpace(todoProject)) {
			return false
		}
		if !sameOrigin {
			return false
		}
		if taskMachine != "" && len(todoMachines) > 0 {
			return slices.ContainsFunc(todoMachines, func(m string) bool { return sameMachine(taskMachine, m) })
		}
		return true
	}

	// 3. Both tasks name concrete non-scratch folders: require matching directory (and machine when known). A host
	//    directory on either side matches nothing; rule 4 still does not apply, since a folder was named.
	if !taskScratch && taskDir != "" && len(todoDirs) > 0 {
		for _, td := range todoDirs {
			if taskHost || td.host || td.dir != taskDir {
				continue
			}
			if taskMachine == "" || td.machine == "" || sameMachine(taskMachine, td.machine) {
				return true
			}
		}
		return false
	}

	// 4. Neither side has concrete folder/repo scope: match on project + direction/origin (+ machine if set).
	if !taskScratch && taskRepo == "" && taskDir == "" && !todoHasScratch && len(todoRepos) == 0 && len(todoDirs) == 0 {
		if !strings.EqualFold(strings.TrimSpace(project), strings.TrimSpace(todoProject)) {
			return false
		}
		if !sameOrigin {
			return false
		}
		if taskMachine != "" && len(todoMachines) > 0 {
			return slices.ContainsFunc(todoMachines, func(m string) bool { return sameMachine(taskMachine, m) })
		}
		return true
	}

	return false
}
