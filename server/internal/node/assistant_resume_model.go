package node

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Claude Code resumes a session on the model the session last ran on, unless --model, ANTHROPIC_MODEL or one of the
// ANTHROPIC_DEFAULT_*_MODEL variables names one; a "model" in its settings does not stop that. An assistant
// conversation whose model configuration names no model runs on its launcher's default, and the app says so. Resumed
// without --model it kept the model of an earlier start instead, and once the gateway dropped that model every turn
// failed while the app still said "default" (#2487). resumeModel says what to pass instead.

// claudeModelVars make Claude Code run the model they name rather than the resumed session's.
var claudeModelVars = []string{"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_FABLE_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL",
	"ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL"}

// resumeModel is the --model a Claude Code conversation resumed in cwd through launcher with no configured model
// starts with (settings: the --settings it gets): what a new session of that launcher would run on, the "model" of
// Claude Code's settings (managed, --settings, the project's local and shared ones, the user's, in that order), else
// "default". "" when the launcher names a model itself (its --model, a model variable in its environment, the shell's
// or a settings env), so Claude Code runs that one anyway, and when how it starts cannot be seen: a managed launcher
// (it always names its model), a wrapper script, a probe that failed.
func (n *Node) resumeModel(launcher, cwd, settings, configDir string) string {
	if _, managed := n.managedLauncher(launcher); managed {
		return ""
	}
	model, _ := n.resumeModelOf(launcher, cwd, settings, configDir)
	return model
}

// resumeModelOf is resumeModel for a launcher that is not managed, and whether what it starts claude with could be
// seen: false for a launcher the probe cannot follow (a wrapper script, a probe that failed or found another agent)
// and for a settings "model" that is no model id; "" with true when the launcher names its model itself.
func (n *Node) resumeModelOf(launcher, cwd, settings, configDir string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, err := n.keptProbe(ctx, launcher) // the probe the message's checks just read (#9097)
	if err != nil || p.Agent != "claude" || p.Shell == nil {
		return "", false
	}
	if indexOf(p.Args, "-m", "--model") >= 0 || slices.ContainsFunc(p.Args, func(a string) bool { return strings.HasPrefix(a, "--model=") }) {
		return "", true
	}
	configDir = proto.ExpandHome(configDir, n.home)
	if settings == "" {
		settings = settingsArg(p.Args)
	}
	// Highest first: administrator drop-ins (last alphabetical file wins) then managed settings,
	// then --settings, then the project's local and shared settings, then the user's.
	var files []string
	for _, d := range claudeManagedSettingsDirs {
		if ents, err := os.ReadDir(d); err == nil {
			var dropIns []string
			for _, e := range ents {
				if name := e.Name(); !e.IsDir() && strings.HasSuffix(name, ".json") && !strings.HasPrefix(name, ".") {
					dropIns = append(dropIns, filepath.Join(d, name))
				}
			}
			slices.Sort(dropIns)
			slices.Reverse(dropIns)
			files = append(files, dropIns...)
		}
	}
	files = append(files, claudeManagedSettings...)
	if settings != "" {
		files = append(files, settings)
	}
	if cwd != "" {
		files = append(files, filepath.Join(cwd, ".claude", "settings.local.json"), filepath.Join(cwd, ".claude", "settings.json"))
	}
	if configDir != "" {
		files = append(files, filepath.Join(configDir, "settings.json"))
	}
	// Resolve env highest-precedence first so settings env (and explicit empty overrides) beat
	// lower settings layers, launcher exports (p.Env), and inherited shell vars (excluding p.Unset).
	env := make(map[string]string, len(p.Shell)+len(p.Env))
	setEnv := func(k, v string) {
		if _, set := env[k]; !set {
			env[k] = v
		}
	}
	model := ""
	for _, f := range files {
		s, err := readLauncherSettings(f, cwd, n.home)
		if err != nil {
			continue
		}
		if senv, ok := s["env"].(map[string]any); ok {
			for k, raw := range senv {
				if v, ok := raw.(string); ok {
					setEnv(k, v)
				}
			}
		}
		if m, ok := s["model"].(string); ok && model == "" {
			model = strings.TrimSpace(m)
		}
	}
	for k, v := range p.Env {
		setEnv(k, v)
	}
	for k, v := range p.Shell {
		if !slices.Contains(p.Unset, k) {
			setEnv(k, v)
		}
	}
	for _, k := range claudeModelVars {
		if env[k] != "" {
			return "", true
		}
	}
	if model == "" {
		return "default", true
	}
	if !proto.ValidModelID(model) {
		return "", false
	}
	return model, true
}
