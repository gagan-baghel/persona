//go:build !persona_without_web_publishing && !persona_core_only

package all

import (
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func init() { wantStandards = append(wantStandards, "web-publishing") }

func TestWebPublishingHasOneStandardProducer(test *testing.T) {
	count := 0
	for _, program := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if program.Module != "web-publishing" {
			continue
		}
		count++
		manifest, err := extension.Parse(program.Manifest)
		if err != nil || len(manifest.Permissions.Hub) != 0 || manifest.Permissions.FullHub() || len(manifest.MCPTools()) != 3 || manifest.ID != program.Module || program.Subcommand != manifest.ID || program.Run == nil || !program.EnabledByDefault || len(program.Locales) != 3 {
			test.Fatalf("invalid standard publishing program: %v", err)
		}
	}
	if count != 1 {
		test.Fatalf("got %d standard publishing producers", count)
	}
	for _, module := range Builtin() {
		if module.Info().ID == "web-publishing" {
			test.Fatal("publishing still registered in the module kernel")
		}
	}
}
