package writeboundary

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/nwverse/persona/server/internal/writeboundary/ossandbox"
)

// BuildSandboxPrefix builds an OS write-denial command prefix restricting a process to
// boundary roots, tempDir, and engine-specific runtime dirs.
func BuildSandboxPrefix(bin, home, tempDir string, boundaryRoots, engineRoots []string) ([]string, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil, fmt.Errorf("assistant write sandbox is unavailable on %s", runtime.GOOS)
	}
	roots := append(append([]string{}, boundaryRoots...), tempDir)
	roots = append(roots, engineRoots...)
	canonical := CanonicalRoots(home, roots)
	if len(canonical) == 0 {
		return nil, errors.New("main conversation write sandbox has no writable directories")
	}
	for _, dir := range canonical {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("prepare main conversation write sandbox: %w", err)
		}
	}
	prefix, err := ossandbox.Prefix(bin, canonical)
	if err != nil {
		return nil, err
	}
	return append([]string{"/usr/bin/env", "TMPDIR=" + tempDir}, prefix...), nil
}

// WrapSandboxCmd returns a copy of cmd prefixed with the OS write-denial wrapper.
func WrapSandboxCmd(prefix []string, cmd *exec.Cmd) *exec.Cmd {
	argv := append(slices.Clone(prefix), cmd.Path)
	argv = append(argv, cmd.Args[1:]...)
	wrapped := exec.Command(argv[0], argv[1:]...)
	wrapped.Dir, wrapped.Env = cmd.Dir, cmd.Env
	return wrapped
}

// ClaudeSandboxRoots returns the Claude Code state directories required inside the sandbox.
func ClaudeSandboxRoots(config, memoryKey string) []string {
	roots := []string{filepath.Join(config, "projects", memoryKey)}
	for _, name := range []string{"debug", "session-env", "shell-snapshots", "todos", "tasks", "plans", "telemetry"} {
		roots = append(roots, filepath.Join(config, name))
	}
	return roots
}

// CodexSandboxRoots returns the Codex state directories required inside the sandbox.
func CodexSandboxRoots(home string) []string {
	if home == "" {
		return nil
	}
	var private []string
	for _, path := range []string{"sessions", "archived_sessions", "logs", "log", "tmp", "shell_snapshots", "memories", "sqlite"} {
		private = append(private, filepath.Join(home, path))
	}
	return private
}

// CodexBoundaryPolicy returns the Codex workspaceWrite sandbox policy for the given writable roots.
func CodexBoundaryPolicy(roots []string) map[string]any {
	return map[string]any{
		"type": "workspaceWrite", "writableRoots": roots, "networkAccess": true,
		"excludeTmpdirEnvVar": true, "excludeSlashTmp": true,
	}
}
