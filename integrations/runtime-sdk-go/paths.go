package runtimesdk

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// runtimePipePattern matches the Windows named-pipe endpoint the node publishes
// in the runtime.pipe handover file. It is the same shape the node writes
// (server/internal/node/runtimepipe_windows.go).
var runtimePipePattern = regexp.MustCompile(`^\\\\\.\\pipe\\persona-runtime-[0-9a-f]{16,64}$`)

// personaStateDir resolves the Persona runtime home directory: PERSONA_HOME
// when set, otherwise ~/.persona. "~" and relative PERSONA_HOME values are
// resolved against the user home exactly as the node's identity package does
// (server/internal/identity/paths.go normalizeExplicitRoot). It returns "" when
// the user home cannot be determined.
func personaStateDir() string {
	if root := strings.TrimSpace(os.Getenv("PERSONA_HOME")); root != "" {
		return normalizePersonaHome(root)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".persona")
}

func normalizePersonaHome(root string) string {
	home, _ := os.UserHomeDir()
	switch {
	case root == "~":
		return home
	case strings.HasPrefix(root, "~/"):
		return filepath.Join(home, root[2:])
	case !filepath.IsAbs(root):
		return filepath.Join(home, root)
	default:
		return filepath.Clean(root)
	}
}

// readRuntimePipeEndpoint reads the Windows named-pipe name the node publishes
// in <stateDir>/runtime.pipe and validates its shape. It returns "" when the
// file is absent or its content is not a valid pipe name.
func readRuntimePipeEndpoint(stateDir string) string {
	raw, err := os.ReadFile(filepath.Join(stateDir, "runtime.pipe"))
	if err != nil {
		return ""
	}
	name := string(raw)
	if !runtimePipePattern.MatchString(name) || strings.ContainsAny(name, "\r\n") {
		return ""
	}
	return name
}

// defaultWindowsSocketPath resolves the Windows endpoint inside stateDir:
// the published named pipe when runtime.pipe holds a valid name, else the
// runtime.sock fallback (AF_UNIX on Windows).
func defaultWindowsSocketPath(stateDir string) string {
	if name := readRuntimePipeEndpoint(stateDir); name != "" {
		return name
	}
	return filepath.Join(stateDir, "runtime.sock")
}
