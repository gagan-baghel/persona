package models

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestClassifyDiscoveredEntry(t *testing.T) {
	cases := []struct {
		name     string
		launcher proto.Launcher
		want     entryClass
	}{
		// Core: Persona-managed / live channel projections
		{"managed claude", proto.Launcher{Name: "gw-primary", Source: "persona", Agent: "claude"}, entryClassCore},
		{"managed agy", proto.Launcher{Name: "agy-gw", Source: "persona", Agent: "agy"}, entryClassCore},
		// Core: official four native engines
		{"builtin claude", proto.Launcher{Name: "claude", Source: "builtin"}, entryClassCore},
		{"zshrc plain claude", proto.Launcher{Name: "claude", Source: "zshrc"}, entryClassCore},
		{"path plain codex", proto.Launcher{Name: "codex", Agent: "codex", Source: "path"}, entryClassCore},
		{"zshrc plain codex", proto.Launcher{Name: "codex", Agent: "codex", Source: "zshrc"}, entryClassCore},
		{"builtin cursor", proto.Launcher{Name: "cursor", Agent: "cursor", Source: "builtin"}, entryClassCore},
		{"path plain cursor", proto.Launcher{Name: "cursor", Agent: "cursor", Source: "path"}, entryClassCore},
		{"zshrc plain cursor", proto.Launcher{Name: "cursor", Agent: "cursor", Source: "zshrc"}, entryClassCore},
		{"empty source cursor", proto.Launcher{Name: "cursor", Agent: "cursor"}, entryClassCore},
		{"builtin companion agy", proto.Launcher{Name: "agy", Agent: "agy", Source: "agy", BuiltinCompanion: true}, entryClassCore},
		{"legacy antigravity agy", proto.Launcher{Name: "agy", Agent: "agy", Source: "antigravity"}, entryClassCore},
		{"cli fallback agy", proto.Launcher{Name: "agy", Agent: "agy", Source: "zshrc"}, entryClassCore},

		// Discovered External: runtime sockets
		{"dsh runtime", proto.Launcher{Name: "dsh", Agent: "dsh", Source: "dsh"}, entryClassDiscoveredExternal},
		{"embedded runtime", proto.Launcher{Name: "embedded-rt", Agent: "dsh", Source: "embedded-rt"}, entryClassDiscoveredExternal},
		{"dsh sub-provider", proto.Launcher{Name: "provider-a", Agent: "dsh", Source: "dsh"}, entryClassDiscoveredExternal},
		{"pi-web runtime", proto.Launcher{Name: "pi-web", Agent: "pi", Source: "pi-files"}, entryClassDiscoveredExternal},
		{"paseo runtime", proto.Launcher{Name: "grok", Agent: "grok", Source: "paseo"}, entryClassDiscoveredExternal},
		{"paseo cursor runtime", proto.Launcher{Name: "cursor", Agent: "paseo", Source: "paseo"}, entryClassDiscoveredExternal},
		{"opencode runtime", proto.Launcher{Name: "opencode", Agent: "opencode", Source: "opencode"}, entryClassDiscoveredExternal},
		{"external adapter named cursor", proto.Launcher{Name: "cursor", Agent: "cursor", Source: proto.ExternalLauncherSource}, entryClassDiscoveredExternal},
		// Discovered External: non-core CLI probes
		{"pi cli", proto.Launcher{Name: "pi", Agent: "pi", Source: "zshrc"}, entryClassDiscoveredExternal},
		{"omp cli", proto.Launcher{Name: "omp", Agent: "omp", Source: "zshrc"}, entryClassDiscoveredExternal},
		{"traex cli", proto.Launcher{Name: "traex", Agent: "traex", Source: "zshrc"}, entryClassDiscoveredExternal},
		// Discovered External: desktop apps
		{"claude desktop", proto.Launcher{Name: "claude-desktop", Agent: "claude", Source: proto.SourceClaudeDesktop}, entryClassDiscoveredExternal},
		{"codex app", proto.Launcher{Name: "codex-app", Agent: "codex", Source: proto.SourceCodexApp}, entryClassDiscoveredExternal},
		// Discovered External: custom shell / PATH wrappers
		{"custom zshrc wrapper", proto.Launcher{Name: "work", Source: "zshrc"}, entryClassDiscoveredExternal},
		{"custom path wrapper", proto.Launcher{Name: "cc-gw", Source: "path", BaseURL: "https://gw.example.com"}, entryClassDiscoveredExternal},
		{"claude wrapper with base url", proto.Launcher{Name: "claude", Source: "zshrc", BaseURL: "https://gw.example.com"}, entryClassDiscoveredExternal},
		{"cursor wrapper with base url", proto.Launcher{Name: "cursor", Agent: "cursor", Source: "zshrc", BaseURL: "https://gw.example.com"}, entryClassDiscoveredExternal},
		{"cursor name with other agent", proto.Launcher{Name: "cursor", Agent: "dsh", Source: "zshrc"}, entryClassDiscoveredExternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyDiscoveredEntry(tc.launcher); got != tc.want {
				t.Fatalf("classifyDiscoveredEntry(%+v) = %q, want %q", tc.launcher, got, tc.want)
			}
		})
	}
}
