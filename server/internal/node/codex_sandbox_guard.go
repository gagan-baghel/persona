package node

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/shellcmd"
	"github.com/nwverse/persona/server/internal/writeboundary"
)

// Codex protects these children as read-only within each workspace-write root.
// A symlink here makes the Linux sandbox fail before any command can execute.
func guardCodexWritableSymlinks(ctx context.Context, argv, env []string, cwd, home string) error {
	if codexOnRemote(argv) {
		return nil
	}
	roots := []string{cwd}
	var overrideRoots []string
	for i := 1; i < len(argv); i++ {
		if argv[i] == "--" {
			break
		}
		flag, value, hasValue := strings.Cut(argv[i], "=")
		if flag == "-c" || flag == "--config" {
			if !hasValue && i+1 < len(argv) {
				i++
				value = argv[i]
			}
			if key, raw, ok := strings.Cut(value, "="); ok && strings.TrimSpace(key) == "sandbox_workspace_write.writable_roots" {
				overrideRoots = writeboundary.TOMLPathArray(raw, tomlScalar)
			}
			continue
		}
		if flag != "--add-dir" && flag != "--cd" && flag != "-C" {
			if codexValueFlags[flag] && !hasValue {
				i++
			}
			continue
		}
		if !hasValue && i+1 < len(argv) {
			i++
			value = argv[i]
		}
		if flag == "--add-dir" {
			roots = append(roots, value)
		} else {
			roots[0] = value
		}
	}
	effective := proto.ExpandHome(roots[0], home)
	if !filepath.IsAbs(effective) {
		effective = filepath.Join(cwd, effective)
	}
	if resolved, err := filepath.EvalSymlinks(effective); err == nil {
		effective = resolved
	}
	roots[0] = effective
	configs := writeboundary.CodexGuardConfigPaths(envValue(env, "CODEX_HOME"), effective, home)
	reason := codexSandboxModeReason(argv, env, home, configs...)
	if reason == nil || reason.Key != "node-doctor.sandbox_codex_own" || reason.Args["mode"] != "workspace-write" {
		return nil
	}
	var configuredRoots []string
	for _, path := range configs {
		if body, err := os.ReadFile(path); err == nil {
			if parsed := writeboundary.CodexConfigWritableRoots(string(body), tomlScalar); parsed != nil {
				configuredRoots = parsed
			}
		}
	}
	if overrideRoots != nil {
		configuredRoots = overrideRoots
	}
	roots = append(roots, configuredRoots...)
	for i, root := range roots {
		root = proto.ExpandHome(root, home)
		if root == "" {
			root = cwd
		}
		if !filepath.IsAbs(root) {
			root = filepath.Join(effective, root)
		}
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
		roots[i] = root
	}
	return checkCodexSandboxRootLinks(ctx, roots)
}

func checkCodexSandboxRootLinks(ctx context.Context, roots []string) error {
	return writeboundary.CheckCodexSandboxRootLinks(roots, func(name string) error {
		return refusal("codex_writable_symlink", i18n.T(i18n.From(ctx), "rpc-errors.codex_writable_symlink", i18n.Args{"name": name}), nil)
	})
}

func (n *Node) checkCodexWritableSymlinks(ctx context.Context, launch host.Launcher, launcher string, argv []string, cwd string) error {
	env := append(os.Environ(), codexPaneEnv(launch)...)
	env = append(withoutEnv(env, []string{"CODEX_HOME"}), "CODEX_HOME="+n.codexHome())
	for len(argv) > 0 && shellcmd.AssignRe.MatchString(argv[0]) {
		key, _, _ := strings.Cut(argv[0], "=")
		env = append(withoutEnv(env, []string{key}), argv[0])
		argv = argv[1:]
	}
	if managed, ok := n.managedLauncher(launcher); ok && len(argv) >= 3 && argv[0] == n.bin && argv[1] == "launch" {
		if managed.Env != "" {
			return nil
		} // final provider environment is checked by Launch
		argv = append(append([]string{"codex"}, managed.Args...), argv[3:]...)
		if envValue(env, codexBypassEnv) == "1" {
			argv = codexBypassArgs(argv)
		}
	}
	// Use the node's scoped config home for this preflight. The native launch
	// repeats it with the shell/provider's final environment before exec.
	return guardCodexWritableSymlinks(ctx, argv, env, cwd, n.home)
}
