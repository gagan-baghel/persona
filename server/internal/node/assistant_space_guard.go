package node

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/identity"
)

// spaceSystemDenyRules protect a Space conversation's own control files from its native file tools (including those
// of the subagents it launches): the Space's instruction files and its manager-owned .space state. Ordinary user
// directories in the Space stay writable, and SPACE.md remains available through the normal space-state flow.
//
// As with healthDenyRules, these are absolute Edit rules: they hold over allow and bypass-permissions choices. Bash
// is not covered by path permission rules; the command gate and the runtime write boundary remain separate layers.
func spaceSystemDenyRules(cwd string) []string {
	if cwd == "" {
		return nil
	}
	roots := map[string]bool{}
	addRoot := func(root string) {
		if root == "" {
			return
		}
		root = filepath.Clean(root)
		roots[root] = true // the logical path the process was started with
		if real, err := filepath.EvalSymlinks(root); err == nil {
			roots[real] = true // the same Space reached through its physical path
		}
	}
	addRoot(findSpaceRoot(cwd))
	if realCwd, err := filepath.EvalSymlinks(cwd); err == nil {
		if realRoot := findSpaceRoot(realCwd); realRoot != "" {
			addRoot(realRoot)
			addRoot(logicalSpaceRoot(cwd, realCwd, realRoot))
		}
	}
	var rules []string
	for dir := range roots {
		p := filepath.ToSlash(dir)
		if p == "" {
			continue
		}
		if p[0] != '/' {
			p = "/" + p // a Windows drive path
		}
		for _, name := range []string{"CLAUDE.md", "AGENTS.md"} {
			rule := "Edit(/" + p + "/" + name + ")"
			if !slices.Contains(rules, rule) {
				rules = append(rules, rule)
			}
		}
		rule := "Edit(/" + p + "/.space/**)"
		if !slices.Contains(rules, rule) {
			rules = append(rules, rule)
		}
	}
	return rules
}

// logicalSpaceRoot maps a physical Space root back through a symlinked cwd: cwd=link/trips and
// realRoot=/actual/space become link for the logical root. It returns "" when the relative path is not below root.
func logicalSpaceRoot(cwd, realCwd, realRoot string) string {
	rel, err := filepath.Rel(realRoot, realCwd)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	root := filepath.Clean(cwd)
	if rel == "." {
		return root
	}
	for range strings.Split(rel, string(filepath.Separator)) {
		root = filepath.Dir(root)
	}
	return root
}

// findSpaceRoot returns the Space directory containing path without resolving symlinks, or "" for the main
// assistant and any ordinary project. SpaceOf recognizes default tracks and manager-named tracks.
func findSpaceRoot(path string) string {
	if path == "" {
		return ""
	}
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		if identity.IsAssistantDir(p) && identity.SpaceOf(p) == "" {
			return "" // the main assistant's control plane: never climb into an ancestor .space directory
		}
		if identity.SpaceOf(p) != "" || spaceMarkerDir(p) {
			return p
		}
		parent := filepath.Dir(p)
		if parent == p {
			return ""
		}
	}
}

// spaceMarkerDir recognizes a prepared custom Space only when both its manager-owned .space directory and its
// SPACE.md are present. Requiring SPACE.md keeps an unrelated ancestor's .space directory from becoming a deny root.
func spaceMarkerDir(path string) bool {
	st, err := os.Stat(filepath.Join(path, ".space"))
	if err != nil || !st.IsDir() {
		return false
	}
	md, err := os.Stat(filepath.Join(path, "SPACE.md"))
	return err == nil && md.Mode().IsRegular()
}
