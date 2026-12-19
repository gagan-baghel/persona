package models

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// Only a runtime's own launchers take the main chat's and Agents' recheck: not the desktop apps' (their check runs no
// prompt and always fails, so it would keep a failure alive for good), an external source's, or the shell's and
// Persona's own (checked every interval anyway).
func TestRuntimeLauncherForHealth(t *testing.T) {
	for _, tc := range []struct {
		l    proto.Launcher
		want bool
	}{
		{agyRuntimeLauncher, true},
		{dshRuntimeLauncher, true},
		{proto.Launcher{Name: "grok", Source: "paseo", Agent: "grok"}, true},
		{proto.Launcher{Name: "claude-desktop", Source: proto.SourceClaudeDesktop}, false},
		{proto.Launcher{Name: "codex-app", Source: "codex_app", Agent: "codex"}, false},
		{proto.Launcher{Name: "external_example", Source: proto.ExternalLauncherSource}, false},
		{proto.Launcher{Name: "work", Source: "zshrc"}, false},
		{proto.Launcher{Name: "wrap", Source: "path"}, false},
		{proto.Launcher{Name: "gw", Source: "persona"}, false},
		{proto.Launcher{Name: "claude", Source: "builtin"}, false},
		{proto.Launcher{Name: "old"}, false},
	} {
		if got := runtimeLauncher(tc.l); got != tc.want {
			t.Errorf("%+v: %v, want %v", tc.l, got, tc.want)
		}
	}
}
