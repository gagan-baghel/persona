package builtinext

// builtin_program_module.go is the generic registry mapping a built-in node program id (the ids advertised in a
// node's node.info.builtin_programs, e.g. "cua" and "ego") to the optional server module that provides it.
//
// Core's extension manager (internal/extmgr) reads this registry to switch-filter programs in node.info and to gate
// the per-program surfaces and tools. Module composition roots (internal/modules/all) populate it from init through
// RegisterBuiltinProgramModule, exactly as they populate the program and standard-extension registries above.
//
// Ownership and build presence are two facts. The program->module ownership is a stable product fact and is registered
// from a build-tag-free composition file, so a trimmed hub (persona_core_only / persona_without_computer_use) still
// knows that ego/cua belong to computer-use. The provider itself registers presence through
// RegisterBuiltinProgramModulePresent only from the tagged file that links it; a trimmed build excludes that file, so
// the owner is known but reads as absent and Core withdraws the surfaces instead of falling back to "no owner, always
// on".
//
// It lives in this neutral package rather than in internal/extmgr so the composition root can register without
// importing extmgr. That edge would reverse package initialization in extmgr's re-executed connector fixture: the
// fixture child runs its registration init from the extmgr test package, which would then initialize before
// modules/all and therefore before the GitHub program was registered.
//
// The "iphone" -> "phone-extra" and "imessage" -> "imessage" pairings predate this seam and remain defaults until
// their own composition roots move onto RegisterBuiltinProgramModule; their behavior is unchanged. They are not
// presence-tracked here because extmgr's module gate (programModuleOn) only consults this registry for the
// seam-migrated ego/cua programs.

import (
	"sync"

	"github.com/nwverse/persona/server/internal/moduleswitch"
)

var (
	builtinProgramModuleMu sync.RWMutex
	builtinProgramModules  = map[string]string{
		"iphone":   "phone-extra",
		"imessage": "imessage",
	}
	// builtinProgramModulePresent names the owner modules whose provider is compiled into this binary. A module absent
	// from the map is not present in the build (or is a legacy default that does not use the presence gate).
	builtinProgramModulePresent = map[string]bool{}
)

// RegisterBuiltinProgramModule records that the built-in node program programID is provided by moduleID. Composition
// roots call it from init; the same pairing may be registered more than once (the test binary links both the
// composition root and a test harness). A conflicting owner is a wiring bug and panics.
func RegisterBuiltinProgramModule(programID, moduleID string) {
	builtinProgramModuleMu.Lock()
	defer builtinProgramModuleMu.Unlock()
	if old, ok := builtinProgramModules[programID]; ok && old != moduleID {
		panic("builtinext: built-in program " + programID + " is owned by both modules " + old + " and " + moduleID)
	}
	builtinProgramModules[programID] = moduleID
}

// BuiltinProgramModule returns the module owning programID and whether one is registered.
func BuiltinProgramModule(programID string) (string, bool) {
	builtinProgramModuleMu.RLock()
	defer builtinProgramModuleMu.RUnlock()
	m, ok := builtinProgramModules[programID]
	return m, ok
}

// RegisterBuiltinProgramModulePresent records that moduleID's provider is linked into this binary. The tagged
// composition file for a module calls this only in builds that include the module; a trimmed build omits the call.
// Idempotent, so the composition root and a test harness may both register the full-build state.
//
// The first registration also records the module's seam (moduleswitch.Provided): the programs it owns are available
// while it is present and switched on, and withdrawn once it is switched off, the rule extmgr's programModuleOn
// applies. internal/moduleswitch/switchtest checks the composition root against it.
func RegisterBuiltinProgramModulePresent(moduleID string) {
	builtinProgramModuleMu.Lock()
	defer builtinProgramModuleMu.Unlock()
	if builtinProgramModulePresent[moduleID] {
		return
	}
	builtinProgramModulePresent[moduleID] = true
	moduleswitch.Provided("builtinext.RegisterBuiltinProgramModulePresent", moduleID, func(s moduleswitch.Set) bool {
		return BuiltinProgramModulePresent(moduleID) && s.On(moduleID)
	})
}

// BuiltinProgramModulePresent reports whether moduleID's provider is compiled into this binary. It returns false for
// a module the build trimmed away and for one that never registered presence; callers that still serve legacy
// ownership defaults must not use it as a build gate.
func BuiltinProgramModulePresent(moduleID string) bool {
	builtinProgramModuleMu.RLock()
	defer builtinProgramModuleMu.RUnlock()
	return builtinProgramModulePresent[moduleID]
}
