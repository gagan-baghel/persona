package node

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/shellcmd"
)

// nativeModelRunCodexCommand uses argv, a working directory and file stdin, with no PowerShell or Bash prerequisite.
// Parsed aliases can run natively too; functions and scripts retain their shell environment.
func (n *Node) nativeModelRunCodexCommand(ctx context.Context, launcher string, args []string, dir string, input *os.File) (*exec.Cmd, bool, error) {
	env := os.Environ()
	words, ok := n.codexArgv(launcher)
	if !ok {
		return nil, false, nil
	}
	for len(words) > 0 && shellcmd.AssignRe.MatchString(words[0]) {
		name, _, _ := strings.Cut(words[0], "=")
		env = append(withoutEnv(env, []string{name}), words[0])
		words = words[1:]
	}
	if len(words) == 0 {
		return nil, true, fmt.Errorf("model.run: Codex launcher has no executable")
	}
	if filepath.IsAbs(words[0]) && filepath.Ext(words[0]) == "" {
		return nil, false, nil // a discovered POSIX wrapper, not a native Windows executable
	}
	// Do not reinterpret a custom wrapper (for example ssh or a shell function) as the local Codex executable.
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(words[0])), ".exe")
	if name != "codex" && name != "codex.cmd" {
		return nil, false, nil
	}
	path, err := exec.LookPath(words[0])
	if err != nil && name == "codex" && filepath.Dir(words[0]) == "." {
		path = agentExecutableOnDisk("codex")
	}
	if path == "" {
		return nil, true, fmt.Errorf("model.run: Codex executable not found; add its bin directory to the node PATH")
	}
	// An extensionless wrapper found by discovery still needs its shell. Native .exe and npm's supported .cmd shim
	// are never retried through a shell after failure: an auth, isolation or provider error must remain a failure.
	if ext := strings.ToLower(filepath.Ext(path)); ext != ".exe" && ext != ".com" && ext != ".cmd" && ext != ".bat" {
		return nil, false, nil
	}
	cmd, err := n.resolvedCodexCommand(ctx, path, append(words, args...), env, dir, input)
	return cmd, true, err
}
