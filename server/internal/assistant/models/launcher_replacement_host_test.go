package models

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestLauncherInsteadPrefersAgyThenClaudeThenCodex(t *testing.T) {
	agy := proto.Launcher{Name: "agy", Agent: "agy", Source: proto.HostAgy}
	claude := proto.Launcher{Name: "claude", Agent: "claude", Source: "zshrc"}
	wrapper := proto.Launcher{Name: "gw-claude", Agent: "claude", Source: "persona"}
	codex := proto.Launcher{Name: "codex", Agent: "codex", Source: "zshrc"}
	codexApp := proto.Launcher{Name: "codex-app", Agent: "codex", Source: "codex_app"}

	cases := []struct {
		name string
		dev  assistantwire.Device
		list []proto.Launcher
		want string
	}{
		{
			name: "all three available picks agy first",
			dev:  assistantwire.Device{ClaudeVersion: "2.1.300"},
			list: []proto.Launcher{codex, claude, agy},
			want: "agy",
		},
		{
			name: "no agy falls back to claude instead of codex",
			dev:  assistantwire.Device{ClaudeVersion: "2.1.300"},
			list: []proto.Launcher{codex, wrapper},
			want: "claude",
		},
		{
			name: "no agy and no plain claude picks claude wrapper before codex",
			dev:  assistantwire.Device{},
			list: []proto.Launcher{codex, wrapper},
			want: "gw-claude",
		},
		{
			name: "only codex available uses codex as last resort",
			dev:  assistantwire.Device{},
			list: []proto.Launcher{codexApp, codex},
			want: "codex",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LauncherInstead(tc.dev, tc.list); got != tc.want {
				t.Fatalf("launcherInstead = %q, want %q", got, tc.want)
			}
		})
	}
}
