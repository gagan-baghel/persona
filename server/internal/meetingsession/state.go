package meetingsession

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// TurnStage says how far a meeting turn mark has been seen: the batch was sent but the turn not yet seen working, or
// the turn was seen started.
//
// The zero TurnStage is no stage; only the constructors make one.
type TurnStage struct{ turnStage uint8 }

const (
	turnStageAwaiting uint8 = 1
	turnStageStarted  uint8 = 2
)

// TurnStageAwaiting is a mark whose turn was sent but never seen starting.
func TurnStageAwaiting() TurnStage { return TurnStage{turnStage: turnStageAwaiting} }

// TurnStageStarted is a mark whose turn was seen working.
func TurnStageStarted() TurnStage { return TurnStage{turnStage: turnStageStarted} }

// Awaiting reports the turn was sent but not seen starting.
func (s TurnStage) Awaiting() bool { return s.turnStage == turnStageAwaiting }

// Started reports the turn was seen starting.
func (s TurnStage) Started() bool { return s.turnStage == turnStageStarted }

// known raises a defect on the zero stage.
func (s TurnStage) known(op string) {
	if s.turnStage == 0 {
		defect.Raise(op, "the zero TurnStage")
	}
}

// Audience says whose conversation a mark belongs to.
//
// The zero Audience is no audience; only the constructors make one.
type Audience struct{ audience uint8 }

const (
	audiencePersona uint8 = 1
	audienceAgent   uint8 = 2
)

// AudiencePersona is an assistant conversation (a Persona chat), whose MCP calls always name it.
func AudiencePersona() Audience { return Audience{audience: audiencePersona} }

// AudienceAgent is an Agent runtime session, whose MCP server may name no session of its own.
func AudienceAgent() Audience { return Audience{audience: audienceAgent} }

// IsPersona reports the mark is an assistant conversation's.
func (a Audience) IsPersona() bool { return a.audience == audiencePersona }

// known raises a defect on the zero audience.
func (a Audience) known(op string) {
	if a.audience == 0 {
		defect.Raise(op, "the zero Audience")
	}
}

// Hold says whether a Just me turn stopped with background work still running.
//
// The zero Hold is no hold; only the constructors make one.
type Hold struct{ hold uint8 }

const (
	holdReleased uint8 = 1
	holdHeld     uint8 = 2
)

// HoldReleased is a stop with no background work left running.
func HoldReleased() Hold { return Hold{hold: holdReleased} }

// HoldHeld is a stop whose background work is still running; its report wakes the same turn.
func HoldHeld() Hold { return Hold{hold: holdHeld} }

// IsHeld reports the turn is kept for running background work.
func (h Hold) IsHeld() bool { return h.hold == holdHeld }

// known raises a defect on the zero hold.
func (h Hold) known(op string) {
	if h.hold == 0 {
		defect.Raise(op, "the zero Hold")
	}
}

// SweepAction is what the expiry sweep does with one mark at a clock reading.
//
// The zero SweepAction is no action; only the constructors make one.
type SweepAction struct{ sweepAction uint8 }

const (
	sweepKeep        uint8 = 1
	sweepDrop        uint8 = 2
	sweepCloseRunMax uint8 = 3
)

// SweepActionKeep leaves the mark unchanged.
func SweepActionKeep() SweepAction { return SweepAction{sweepAction: sweepKeep} }

// SweepActionDrop deletes the mark.
func SweepActionDrop() SweepAction { return SweepAction{sweepAction: sweepDrop} }

// SweepActionCloseRunMax records an unseen end at the clock reading: the turn ran longer than the maximum.
func SweepActionCloseRunMax() SweepAction { return SweepAction{sweepAction: sweepCloseRunMax} }

// IsDrop reports the sweep deletes the mark.
func (a SweepAction) IsDrop() bool { return a.sweepAction == sweepDrop }

// IsCloseRunMax reports the sweep records an end now.
func (a SweepAction) IsCloseRunMax() bool { return a.sweepAction == sweepCloseRunMax }

// known raises a defect on the zero action.
func (a SweepAction) known(op string) {
	if a.sweepAction == 0 {
		defect.Raise(op, "the zero SweepAction")
	}
}
