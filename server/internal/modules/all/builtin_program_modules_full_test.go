//go:build !persona_without_computer_use && !persona_core_only

package all

import (
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
)

// In a full build the tag-free ownership registration and the tagged provider-presence registration are both present.
func TestComputerUseProgramSeamPresentInFullBuild(t *testing.T) {
	for _, id := range []string{"ego", "cua"} {
		mod, ok := builtinext.BuiltinProgramModule(id)
		if !ok || mod != "computer-use" {
			t.Fatalf("BuiltinProgramModule(%q) = %q, %v; want computer-use, true", id, mod, ok)
		}
	}
	if !builtinext.BuiltinProgramModulePresent("computer-use") {
		t.Fatal("computer-use provider must be marked present in a full build")
	}
}
