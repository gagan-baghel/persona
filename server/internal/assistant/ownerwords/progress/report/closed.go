package report

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Kind is a kind as report knows it: waiting on you, working, answered, no answer or settled. The zero Kind is no kind;
// only its constructors make one, and Accept raises a defect on it.
type Kind struct{ kind uint8 }

// KindWaitingOnYou is the waiting on you kind.
func KindWaitingOnYou() Kind { return Kind{kind: 1} }

// KindWorking is the working kind.
func KindWorking() Kind { return Kind{kind: 2} }

// KindAnswered is the answered kind.
func KindAnswered() Kind { return Kind{kind: 3} }

// KindNoAnswer is the no answer kind.
func KindNoAnswer() Kind { return Kind{kind: 4} }

// KindSettled is the settled kind.
func KindSettled() Kind { return Kind{kind: 5} }

// KindVisitor is told which kind it is.
type KindVisitor interface {
	VisitWaitingOnYou()
	VisitWorking()
	VisitAnswered()
	VisitNoAnswer()
	VisitSettled()
}

// Accept tells v which kind it is; the zero Kind is a defect.
func (k Kind) Accept(v KindVisitor) {
	switch k.kind {
	case 1:
		v.VisitWaitingOnYou()
	case 2:
		v.VisitWorking()
	case 3:
		v.VisitAnswered()
	case 4:
		v.VisitNoAnswer()
	case 5:
		v.VisitSettled()
	default:
		defect.Raise("report.Kind.Accept", "the zero Kind")
	}
}

// State is a state as report knows it: working, waiting on you, done for review or stuck. The zero State is no state;
// only its constructors make one, and Accept raises a defect on it.
type State struct{ state uint8 }

// StateWorking is the working state.
func StateWorking() State { return State{state: 1} }

// StateWaitingOnYou is the waiting on you state.
func StateWaitingOnYou() State { return State{state: 2} }

// StateDoneForReview is the done for review state.
func StateDoneForReview() State { return State{state: 3} }

// StateStuck is the stuck state.
func StateStuck() State { return State{state: 4} }

// StateVisitor is told which state it is.
type StateVisitor interface {
	VisitWorking()
	VisitWaitingOnYou()
	VisitDoneForReview()
	VisitStuck()
}

// Accept tells v which state it is; the zero State is a defect.
func (x State) Accept(v StateVisitor) {
	switch x.state {
	case 1:
		v.VisitWorking()
	case 2:
		v.VisitWaitingOnYou()
	case 3:
		v.VisitDoneForReview()
	case 4:
		v.VisitStuck()
	default:
		defect.Raise("report.State.Accept", "the zero State")
	}
}
