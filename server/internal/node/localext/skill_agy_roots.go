package localext

import (
	"os"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/assistantskills"
)

const AgySkillWalkDepth = 64

// AgySkillRoots discovers bounded local skill roots for an Antigravity (agy)
// assistant runtime in deterministic precedence order (workspace ancestors ->
// user -> builtin), deduplicated by canonical path and skill name. The data
// root reader is injected by the node root (it owns the agy data directory).
func AgySkillRoots(cwd, home, dataRoot string) []assistantskills.Root {
	roots := []assistantskills.Root{}
	seen := map[string]bool{}
	addRoot := func(path, source string) {
		if path == "" {
			return
		}
		clean := filepath.Clean(path)
		if seen[clean] {
			return
		}
		real := clean
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			real = resolved
			if seen[real] {
				return
			}
		}
		seen[clean] = true
		seen[real] = true
		roots = append(roots, assistantskills.Root{Path: clean, Source: source})
	}

	realHome := ""
	if home != "" {
		home = filepath.Clean(home)
		if real, err := filepath.EvalSymlinks(home); err == nil {
			realHome = real
		}
	}
	isHome := func(dir string) bool {
		if home == "" {
			return false
		}
		if dir == home {
			return true
		}
		if realHome != "" {
			if real, err := filepath.EvalSymlinks(dir); err == nil && real == realHome {
				return true
			}
		}
		return false
	}

	cleanCwd := filepath.Clean(cwd)
	for dir, depth := cleanCwd, 0; depth < AgySkillWalkDepth; depth++ {
		if isHome(dir) {
			break
		}
		rel, _ := filepath.Rel(cleanCwd, dir)
		addRoot(filepath.Join(dir, ".agents", "skills"), "project · "+filepath.ToSlash(rel))
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	if home != "" {
		addRoot(filepath.Join(home, ".agents", "skills"), "user")
		addRoot(filepath.Join(home, ".gemini", "config", "skills"), "user")
	}
	if os.Getenv("ANTIGRAVITY_CLI_CONFIG_DIR") != "" || home != "" {
		if dataRoot != "" {
			addRoot(filepath.Join(dataRoot, "builtin", "skills"), "builtin")
		}
	}
	return roots
}

// DedupeSkillsByName keeps the first entry per skill name.
func DedupeSkillsByName(entries []assistantskills.Entry) []assistantskills.Entry {
	out := make([]assistantskills.Entry, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		if seen[e.Name] {
			continue
		}
		seen[e.Name] = true
		out = append(out, e)
	}
	return out
}
