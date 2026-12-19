package modelswitch

import (
	"path/filepath"
	"strings"
)

// ClaudeDirInput is everything ResolveClaudeConfigDir needs from the node
// kernel. The root gathers these through its probes, shell and start-dir state.
type claudeDirInput struct {
	SessionScopeDir string
	SessionScopeOK  bool

	LoginShellDir string
	LoginShellOK  bool

	Home string

	Managed bool
	// ManagedConfigDir is the CLAUDE_CONFIG_DIR from the managed provider env
	// and ManagedConfigSet reports whether the variable was present at all.
	ManagedConfigDir string
	ManagedConfigSet bool

	IsPlainClaude  bool
	ClaudeStartDir string

	ProbeOK    bool
	ProbeEnv   map[string]string
	ProbeUnset []string
	ProbeShell map[string]string
}

// ClaudeDirInput is the exported alias of claudeDirInput.
type ClaudeDirInput = claudeDirInput

// ResolveClaudeConfigDir is the pure decision for the config directory a
// terminal launcher's Claude runs with. It preserves the node precedence:
// session scope, managed env, login shell, plain-claude start dir, probe env,
// unset marker, probe shell, then ~/.claude.
func ResolveClaudeConfigDir(in ClaudeDirInput) (string, bool) {
	if in.SessionScopeOK {
		return in.SessionScopeDir, true
	}
	shell := func() (string, bool) {
		if !in.LoginShellOK {
			return "", false
		}
		d := strings.TrimSpace(in.LoginShellDir)
		if d != "" {
			return AbsConfigDir(d, in.Home)
		}
		return filepath.Join(in.Home, ".claude"), true
	}
	if in.Managed {
		if in.ManagedConfigSet {
			return AbsConfigDir(in.ManagedConfigDir, in.Home)
		}
		return shell()
	}
	if in.IsPlainClaude {
		if in.ClaudeStartDir != "" {
			return AbsConfigDir(in.ClaudeStartDir, in.Home)
		}
		return shell()
	}
	if !in.ProbeOK {
		return "", false
	}
	if d, set := in.ProbeEnv["CLAUDE_CONFIG_DIR"]; set {
		return AbsConfigDir(d, in.Home)
	}
	for _, k := range in.ProbeUnset {
		if k == "CLAUDE_CONFIG_DIR" {
			return filepath.Join(in.Home, ".claude"), true
		}
	}
	if d := in.ProbeShell["CLAUDE_CONFIG_DIR"]; d != "" {
		return AbsConfigDir(d, in.Home)
	}
	return filepath.Join(in.Home, ".claude"), true
}
