//go:build !persona_without_office && !persona_core_only

package all

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/kernel"
)

func init() { wantModules = append(wantModules, "office") }

func TestOfficeFeatureFollowsModuleSwitch(t *testing.T) {
	feature := kernel.LoadedModule{ID: "office", Feature: "module.office"}
	for _, disabled := range []bool{false, true} {
		loaded := kernel.New(Builtin(), func(id string) bool { return disabled && id == "office" }, t.Logf)
		if loaded.Loaded("office") == disabled || slices.Contains(loaded.Modules(), feature) == disabled || loaded.Rejected("office") {
			t.Fatalf("office disabled=%t: loaded=%t, skipped=%q", disabled, loaded.Loaded("office"), loaded.Skipped("office"))
		}
	}
}
