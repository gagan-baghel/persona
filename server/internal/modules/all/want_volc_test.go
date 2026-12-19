//go:build !persona_without_volc && !persona_core_only

package all

import (
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func init() { wantModules = append(wantModules, "volc") }

func TestVolcStandardRegistration(test *testing.T) {
	count := 0
	for _, program := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if program.Module == "volc" {
			count++
			if program.Subcommand != "volc" || program.EnabledByDefault || program.DisableBuiltinHandoff || len(program.Locales) != 3 {
				test.Fatal("Volcengine must be an opt-in, localized, transferable standard extension")
			}
		}
	}
	if count != 1 {
		test.Fatalf("got %d standard speech producers", count)
	}
	for _, module := range Builtin() {
		if info := module.Info(); info.ID == "volc" && !info.DefaultOff() && info.HostTarget != nil && info.HostTarget.ID == "volc" {
			return
		}
	}
	test.Fatal("the default-on module switch lost its extension target")
}
