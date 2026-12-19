package node

import (
	"context"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/i18n"
)

// stockOrcaCodexArgv distinguishes the built-in stock launcher from a configured no-op alias
// with the same words. Discovery records alias provenance beside the shared launcher argv map.
func stockOrcaCodexArgv(launcher string, argv []string) bool {
	if launcher != "codex" || len(argv) != 1 || argv[0] != "codex" {
		return false
	}
	launcherCache.Lock()
	configured := launcherCache.codexAliases["codex"]
	if launcherCache.codexAliases == nil {
		// Test fixtures and a start before the first discovery carry no provenance map.
		_, configured = launcherCache.codex["codex"]
	}
	launcherCache.Unlock()
	return !configured
}

// codexOrcaLaunchDefaults follows Orca's stock Codex launch profile. Configured launchers and explicit
// Persona modes do not call this: their own complete launch configuration stays authoritative.
func codexOrcaLaunchDefaults(ctx context.Context, launch host.Launcher, argv []string) ([]string, error) {
	h, ok := launch.(*orcaHost)
	if !ok {
		return argv, nil
	}
	return h.CodexLaunchDefaults(ctx, argv, shellWords, launchPreferencesRefusal)
}

// launchPreferencesRefusal refuses a stock Codex start whose Orca launch settings Persona cannot follow, reason saying
// why: they cannot be read (unreadable), Orca's launcher has a command or environment of its own (custom), its
// arguments need a shell (shell) or leave a quote open (quoting). The hub words it by its reason (apierr's reasonKeys,
// #17057); the words here stay English, as they were for a hub that does not.
func launchPreferencesRefusal(reason string) error {
	return refusal("codex_launch_preferences", i18n.T(i18n.En, "rpc-errors.codex_launch_preferences_"+reason), map[string]any{"reason": reason})
}
