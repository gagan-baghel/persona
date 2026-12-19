//go:build !persona_without_computer_use && !persona_core_only

package all

import (
	"github.com/nwverse/persona/server/internal/builtinext"
	computeruse "github.com/nwverse/persona/server/internal/modules/computer-use"
)

// The computer-use module: the ego browser program and the computer peripherals run on the computers
// (internal/modules/all/node); the manager's list holds its manifest, so a hub announces module.computer-use and a
// connected node keeps the ego bridge on. A build with persona_without_computer_use or persona_core_only leaves the
// module out of both composition roots, so this file (and its presence registration) is compiled out while the
// build-tag-free builtin_program_modules.go still records ego/cua ownership.
func init() {
	modules = append(modules, computeruse.Module{})
	// The provider is linked in this build, so tell the neutral seam the owner is present. The ego/cua ->
	// computer-use ownership itself is registered by builtin_program_modules.go without a build tag; extmgr gates on
	// both presence and the runtime switch (extmgr/AGENTS.md "Must Not": no computer-use-specific case in Core).
	builtinext.RegisterBuiltinProgramModulePresent("computer-use")
}
