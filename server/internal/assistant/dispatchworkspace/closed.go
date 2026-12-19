package dispatchworkspace

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Mode is a requested or resolved workspace mode: auto, project, space or scratch. The zero Mode is no mode; only its
// constructors make one, and Accept raises a defect on it.
type Mode struct{ mode uint8 }

// ModeAuto leaves the decision to the caller's Space and the existing project rules.
func ModeAuto() Mode { return Mode{mode: 1} }

// ModeProject keeps an explicitly selected project directory or workspace.
func ModeProject() Mode { return Mode{mode: 2} }

// ModeSpace uses a managed sibling execution directory and an optional Space delivery subdirectory.
func ModeSpace() Mode { return Mode{mode: 3} }

// ModeScratch uses a host-managed temporary directory unrelated to any Space.
func ModeScratch() Mode { return Mode{mode: 4} }

// ModeVisitor is told which mode it is.
type ModeVisitor interface {
	VisitAuto()
	VisitProject()
	VisitSpace()
	VisitScratch()
}

// Accept tells v which mode it is; the zero Mode is a defect.
func (m Mode) Accept(v ModeVisitor) {
	switch m.mode {
	case 1:
		v.VisitAuto()
	case 2:
		v.VisitProject()
	case 3:
		v.VisitSpace()
	case 4:
		v.VisitScratch()
	default:
		defect.Raise("dispatchworkspace.Mode.Accept", "the zero Mode")
	}
}

// Protection says whether the raw cwd is a main-assistant control directory. The zero Protection is no answer;
// NewCwd always receives one of the constructors.
type Protection struct{ protection uint8 }

// ProtectionOrdinary is a cwd that is not a main-assistant directory.
func ProtectionOrdinary() Protection { return Protection{protection: 1} }

// ProtectionMainAssistant is a main-assistant directory, which no worker may use.
func ProtectionMainAssistant() Protection { return Protection{protection: 2} }

// IsMain reports whether p forbids the cwd as a main-assistant directory.
func (p Protection) IsMain() bool { return p.protection == 2 }
