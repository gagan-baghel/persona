package all

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func TestMailStandardProgramFollowsBuildTags(t *testing.T) {
	want := slices.Contains(wantModules, "mail")
	count := 0
	for _, program := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if program.Module != "mail" {
			continue
		}
		count++
		m, err := extension.Parse(program.Manifest)
		if err != nil {
			t.Fatal(err)
		}
		if m.ID != "mail" || program.Subcommand != m.ID || len(m.Connectors()) != 1 || m.Connectors()[0].ID != m.ID || program.DisableBuiltinHandoff || !program.EnabledByDefault || program.Run == nil {
			t.Fatal("expected a handoff-capable Mail program")
		}
	}
	if count > 1 || (count == 1) != want || builtinext.ProgramOff(moduleswitch.Off("mail"), "mail") != want {
		t.Fatalf("Mail program count %d, compiled %v", count, want)
	}
	found := false
	for _, module := range modules {
		info := module.Info()
		if info.ID != "mail" {
			continue
		}
		found = true
		if info.API != 1 || info.Origin != "builtin" || len(info.HubRoutes)+len(info.MCPTools)+len(info.Settings)+len(info.I18nNamespaces) != 0 {
			t.Fatalf("unexpected Mail kernel slots or identity: %+v", info)
		}
		if info.Feature != "module.mail" || info.HotReload || info.HostTarget == nil || info.HostTarget.Kind != "service" || info.HostTarget.ID != "mail" {
			t.Fatalf("changed Mail settings: %+v", info)
		}
	}
	if found != want {
		t.Fatalf("Mail metadata present: %t, want %t", found, want)
	}
}
