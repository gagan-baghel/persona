package builtinext

import (
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/moduleswitch"
)

// presentRuns gives each run its own module id: the registry and the seam list are process-wide (-count=N).
var presentRuns atomic.Int64

// Presence records one seam for the module, however often it is registered, and the seam follows the switch.
func TestBuiltinProgramModulePresentRecordsSwitchSeam(t *testing.T) {
	module := "builtinext-test-present-" + strconv.FormatInt(presentRuns.Add(1), 10)
	t.Cleanup(func() {
		builtinProgramModuleMu.Lock()
		delete(builtinProgramModulePresent, module)
		builtinProgramModuleMu.Unlock()
	})
	seamsOf := func() []moduleswitch.Seam {
		var out []moduleswitch.Seam
		for _, s := range moduleswitch.Seams() {
			if s.Module == module && s.Port == "builtinext.RegisterBuiltinProgramModulePresent" {
				out = append(out, s)
			}
		}
		return out
	}
	if BuiltinProgramModulePresent(module) || len(seamsOf()) != 0 {
		t.Fatal("a module that registered nothing is present or has a seam")
	}
	RegisterBuiltinProgramModulePresent(module)
	RegisterBuiltinProgramModulePresent(module)
	seams := seamsOf()
	if len(seams) != 1 {
		t.Fatalf("seams after two registrations = %d, want 1", len(seams))
	}
	if !BuiltinProgramModulePresent(module) {
		t.Fatal("the registered module is not present")
	}
	if !seams[0].Present(moduleswitch.Set{}) || !seams[0].Present(moduleswitch.Off("other")) {
		t.Fatal("the seam hands out nothing with the module on")
	}
	if seams[0].Present(moduleswitch.Off(module)) {
		t.Fatal("the seam still hands out the module's programs with it switched off")
	}
}
