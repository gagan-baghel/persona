package writeboundary

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// KnownAgyDirs returns unique cleaned Antigravity CLI state directories from the node's data root and home.
func KnownAgyDirs(agyDataRoot, home string) []string {
	var agy []string
	add := func(p string) {
		if p = proto.ExpandHome(strings.TrimSpace(p), home); p != "" && filepath.IsAbs(p) {
			p = filepath.Clean(p)
			if !slices.Contains(agy, p) {
				agy = append(agy, p)
			}
		}
	}
	add(agyDataRoot)
	if home != "" {
		add(filepath.Join(home, ".gemini", "antigravity-cli"))
	}
	return agy
}

// AgyEngineRoots returns the writable Antigravity engine subdirectories inside the sandbox.
func AgyEngineRoots(agyDirs []string) []string {
	var engineRoots []string
	for _, dir := range agyDirs {
		for _, name := range []string{"brain", "conversations", "logs", "tmp"} {
			engineRoots = append(engineRoots, filepath.Join(dir, name))
		}
	}
	return engineRoots
}

// CheckCodexSandboxRootLinks verifies none of the sensitive dot-directories under roots are symlinks.
func CheckCodexSandboxRootLinks(roots []string, onSymlink func(name string) error) error {
	for _, root := range roots {
		for _, name := range []string{".aws", ".codex", ".agents", ".git"} {
			info, err := os.Lstat(filepath.Join(root, name))
			if err == nil && info.Mode()&os.ModeSymlink != 0 {
				return onSymlink(name)
			}
		}
	}
	return nil
}

// ValidateCodexBoundaryRoots canonicalizes boundaryRoots, ensures cwd lies inside one of them,
// and checks for dangerous dot-directory symlinks.
func ValidateCodexBoundaryRoots(home, cwd string, boundaryRoots []string, onSymlink func(name string) error) ([]string, error) {
	roots := CanonicalRoots(home, boundaryRoots)
	realCwd, err := filepath.EvalSymlinks(cwd)
	if err != nil || !slices.ContainsFunc(roots, func(root string) bool {
		return realCwd == root || strings.HasPrefix(realCwd, root+string(filepath.Separator))
	}) {
		return nil, errors.New("main conversation must start from a writable assistant directory")
	}
	return roots, CheckCodexSandboxRootLinks(roots, onSymlink)
}

// CodexGuardConfigPaths returns ordered Codex config.toml paths from user home down to cwd.
func CodexGuardConfigPaths(codexHomeEnv, cwd, home string) []string {
	codexHome := proto.ExpandHome(codexHomeEnv, home)
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}
	paths := []string{filepath.Join(codexHome, "config.toml")}
	var project []string
	for dir := cwd; dir != ""; dir = filepath.Dir(dir) {
		file := filepath.Join(dir, ".codex", "config.toml")
		if file != paths[0] {
			project = append(project, file)
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	for i := len(project) - 1; i >= 0; i-- {
		paths = append(paths, project[i])
	}
	return paths
}

// CodexConfigWritableRoots extracts sandbox_workspace_write.writable_roots from a Codex TOML body.
func CodexConfigWritableRoots(body string, parseScalar func(string) (any, bool)) []string {
	inWorkspace := false
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inWorkspace = line == "[sandbox_workspace_write]"
			continue
		}
		if key, value, ok := strings.Cut(line, "="); ok && inWorkspace && strings.TrimSpace(key) == "writable_roots" {
			for j := i + 1; ; j++ {
				if roots := TOMLPathArray(value, parseScalar); roots != nil {
					return roots
				}
				if j >= len(lines) {
					break
				}
				value += "\n" + lines[j]
			}
		}
	}
	return nil
}

// TOMLPathArray parses a TOML string array using basic or literal scalars.
func TOMLPathArray(raw string, parseScalar func(string) (any, bool)) []string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "[") {
		return nil
	}
	raw = strings.TrimSpace(raw[1:])
	paths := []string{}
	skip := func() {
		raw = strings.TrimSpace(raw)
		for strings.HasPrefix(raw, "#") {
			_, rest, ok := strings.Cut(raw, "\n")
			if !ok {
				raw = ""
				return
			}
			raw = strings.TrimSpace(rest)
		}
	}
	skip()
	for !strings.HasPrefix(raw, "]") {
		if raw == "" || raw[0] != '\'' && raw[0] != '"' {
			return nil
		}
		quote, end := raw[0], 1
		for end < len(raw) {
			if quote == '"' && raw[end] == '\\' {
				end += 2
				continue
			}
			if raw[end] == quote {
				break
			}
			end++
		}
		if end >= len(raw) {
			return nil
		}
		value, ok := parseScalar(raw[:end+1])
		path, isString := value.(string)
		if !ok || !isString {
			return nil
		}
		paths = append(paths, path)
		raw = strings.TrimSpace(raw[end+1:])
		skip()
		if strings.HasPrefix(raw, ",") {
			raw = strings.TrimSpace(raw[1:])
			skip()
		} else if !strings.HasPrefix(raw, "]") {
			return nil
		}
	}
	return paths
}
