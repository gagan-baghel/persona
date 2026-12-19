package all

// builtin_program_modules.go is the build-tag-free half of the computer-use program ownership.
//
// The program->module relationship is a stable product fact, so it is registered in every build, including
// persona_core_only and persona_without_computer_use. Core's extmgr resolves the owner through the neutral
// builtinext seam and then checks build presence: the tagged computeruse.go registers the provider as present only in
// builds that link it. Keeping ownership here, outside the module's own build constraint, ensures a trimmed hub does
// not fall into extmgr's "no owner registered => core-provided and always on" branch and keep exposing ego/cua.

import "github.com/nwverse/persona/server/internal/builtinext"

func init() {
	builtinext.RegisterBuiltinProgramModule("ego", "computer-use")
	builtinext.RegisterBuiltinProgramModule("cua", "computer-use")
}
