package node

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	machineprobe "github.com/nwverse/persona/server/internal/machineops/probe"
)

func nvmVersionsDirs(home string) []string {
	standard := filepath.Join(home, ".nvm", "versions", "node")
	if root := os.Getenv("NVM_DIR"); filepath.IsAbs(root) {
		if configured := filepath.Join(root, "versions", "node"); configured != standard {
			return []string{configured, standard}
		}
	}
	return []string{standard}
}

func fnmVersionsDirs(home string) []string {
	var raw []string
	if root := os.Getenv("FNM_DIR"); filepath.IsAbs(root) {
		raw = append(raw, filepath.Join(root, "node-versions"))
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(xdg) {
		raw = append(raw, filepath.Join(xdg, "fnm", "node-versions"))
	}
	if runtime.GOOS == "windows" {
		for _, k := range []string{"APPDATA", "LOCALAPPDATA"} {
			if base := os.Getenv(k); filepath.IsAbs(base) {
				raw = append(raw, filepath.Join(base, "fnm", "node-versions"))
			}
		}
	}
	raw = append(raw,
		filepath.Join(home, ".local", "share", "fnm", "node-versions"),
		filepath.Join(home, "Library", "Application Support", "fnm", "node-versions"),
		filepath.Join(home, ".fnm", "node-versions"),
	)
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, dir := range raw {
		clean := filepath.Clean(dir)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

// fnmNodePaths returns Node.js binaries installed by fnm, newest version first within each fnm directory.
func fnmNodePaths(home string) []string {
	relGlob := filepath.Join("*", "installation", "bin", "node")
	if runtime.GOOS == "windows" {
		relGlob = filepath.Join("*", "installation", "node.exe")
	}
	var out []string
	seen := map[string]bool{}
	for _, dir := range fnmVersionsDirs(home) {
		paths, _ := filepath.Glob(filepath.Join(dir, relGlob))
		prefix := dir + string(filepath.Separator)
		slices.SortFunc(paths, func(a, b string) int {
			va, _, _ := strings.Cut(strings.TrimPrefix(a, prefix), string(filepath.Separator))
			vb, _, _ := strings.Cut(strings.TrimPrefix(b, prefix), string(filepath.Separator))
			return machineprobe.CompareVersionNames(vb, va)
		})
		for _, p := range paths {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// launcherNodeDir finds the interpreter paired with an env-node launcher. npm links bin/<command> to
// lib/node_modules/<package>/… under the same installation prefix, including when another bin links to the command.
func launcherNodeDir(exe string) (dir string, needsNode bool) {
	if runtime.GOOS == "windows" {
		return "", false
	}
	script, err := filepath.EvalSymlinks(exe)
	if err != nil || !envNodeScript(script) {
		return "", false
	}
	scriptDir := filepath.Dir(script)
	for dir := scriptDir; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		parent := filepath.Dir(dir)
		if filepath.Base(dir) == "node_modules" && filepath.Base(parent) == "lib" {
			bin := filepath.Join(filepath.Dir(parent), "bin")
			if hasLauncherNode(bin) {
				return bin, true
			}
		}
	}
	if filepath.Base(scriptDir) == "bin" && hasLauncherNode(scriptDir) {
		return scriptDir, true
	}
	if bin := filepath.Dir(exe); hasLauncherNode(bin) {
		return bin, true
	}
	return "", true
}

func hasLauncherNode(dir string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, "node"))
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0
}

func envNodeScript(path string) bool {
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [64]byte
	n, _ := f.Read(head[:])
	line, _, _ := strings.Cut(string(head[:n]), "\n")
	line, ok := strings.CutPrefix(line, "#!")
	return ok && slices.Equal(strings.Fields(line), []string{"/usr/bin/env", "node"})
}
