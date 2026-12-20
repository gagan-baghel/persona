//go:build persona_without_computer_use || persona_core_only

package all

import (
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
)

// A trimmed hub still knows that ego/cua belong to computer-use (the ownership registration is build-tag-free), but
// the provider file is compiled out, so computer-use is not marked present. extmgr's programModuleOn therefore reads
// the owner as unavailable and withdraws the surfaces even though the runtime switch set defaults to on.
func TestComputerUseProgramOwnershipKeptButProviderTrimmed(t *testing.T) {
	for _, id := range []string{"ego", "cua"} {
		mod, ok := builtinext.BuiltinProgramModule(id)
		if !ok || mod != "computer-use" {
			t.Fatalf("BuiltinProgramModule(%q) = %q, %v; want computer-use, true even in a trimmed build", id, mod, ok)
		}
	}
	if builtinext.BuiltinProgramModulePresent("computer-use") {
		t.Fatal("computer-use provider must not be marked present when its tagged composition file is compiled out")
	}
}
