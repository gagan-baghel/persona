package meetingsession

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Phase is a phase as meetingsession knows it: idle, sending, running or ended. The zero Phase is no phase; only its
// constructors make one, and Accept raises a defect on it.
type Phase struct{ phase uint8 }

// PhaseIdle is the idle phase.
func PhaseIdle() Phase { return Phase{phase: 1} }

// PhaseSending is the sending phase.
func PhaseSending() Phase { return Phase{phase: 2} }

// PhaseRunning is the running phase.
func PhaseRunning() Phase { return Phase{phase: 3} }

// PhaseEnded is the ended phase.
func PhaseEnded() Phase { return Phase{phase: 4} }

// PhaseVisitor is told which phase it is.
type PhaseVisitor interface {
	VisitIdle()
	VisitSending()
	VisitRunning()
	VisitEnded()
}

// Accept tells v which phase it is; the zero Phase is a defect.
func (p Phase) Accept(v PhaseVisitor) {
	switch p.phase {
	case 1:
		v.VisitIdle()
	case 2:
		v.VisitSending()
	case 3:
		v.VisitRunning()
	case 4:
		v.VisitEnded()
	default:
		defect.Raise("meetingsession.Phase.Accept", "the zero Phase")
	}
}
