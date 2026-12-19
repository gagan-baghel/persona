//go:build !persona_without_briefing && !persona_core_only

package all

import (
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func init() { wantStandards = append(wantStandards, "briefing") }

func TestBriefingHasOneStandardProducer(test *testing.T) {
	count := 0
	for _, program := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if program.Module != "briefing" {
			continue
		}
		count++
		manifest, err := extension.Parse(program.Manifest)
		if err != nil || manifest.ID != program.Module || program.Subcommand != manifest.ID || program.Run == nil ||
			!program.EnabledByDefault || program.DisableBuiltinHandoff || len(program.Locales) != 3 || manifest.Permissions.FullHub() || len(manifest.Permissions.Hub) != 0 {
			test.Fatalf("invalid standard briefing program: %v", err)
		}
	}
	if count != 1 {
		test.Fatalf("got %d standard briefing producers", count)
	}
	for _, module := range Builtin() {
		if module.Info().ID == "briefing" {
			test.Fatal("briefing still registered in the module kernel")
		}
	}
}
