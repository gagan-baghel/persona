//go:build !persona_without_github && !persona_core_only

package all

import (
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func init() { wantModules = append(wantModules, "github") }

func TestGitHubStandardRegistration(t *testing.T) {
	info := githubMetadata{}.Info()
	if info.ID != "github" || info.Origin != "builtin" || info.API != 1 || info.Feature != "module.github" || !info.HotReload || info.HostTarget == nil || info.HostTarget.Kind != "connector" || info.HostTarget.ID != "github" {
		t.Fatalf("GitHub settings target: %+v", info)
	}
	if len(info.HubRoutes)+len(info.MCPTools)+len(info.Settings)+len(info.I18nNamespaces) != 0 {
		t.Fatalf("unexpected GitHub kernel slots: %+v", info)
	}
	count := 0
	for _, p := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if p.Module != "github" {
			continue
		}
		count++
		m, err := extension.Parse(p.Manifest)
		if err != nil {
			t.Fatal(err)
		}
		if m.ID != "github" || len(m.Connectors()) != 1 || p.Subcommand != m.ID || p.DisableBuiltinHandoff || !p.EnabledByDefault || p.Run == nil {
			t.Fatal("expected a handoff-capable GitHub program with the existing connector default")
		}
	}
	if count != 1 || !builtinext.ProgramOff(moduleswitch.Off("github"), "github") {
		t.Fatalf("GitHub programs: %d", count)
	}
}
