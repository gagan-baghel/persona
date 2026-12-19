package custody

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Class is what a signal about dispatched work asks of the party that answers for it, by custody: the work, or what became of it, comes
// back to that party (Return: a report that it is done, its agents stopped or failed, a delivery arrived); the party
// has to decide something (Decision: a question, a card, a block, a park or look-by time that came); or the party is
// only told (Notice: progress, a routine nudge). It is comparable. The zero Class is no class; only its constructors
// make one, and every method raises a defect on it.
type Class struct{ class uint8 }

// ClassReturn is a signal that hands custody of the work back to the party that answers for it.
func ClassReturn() Class { return Class{class: 1} }

// ClassDecision is a signal that waits on the party's decision.
func ClassDecision() Class { return Class{class: 2} }

// ClassNotice is a signal that only informs the party.
func ClassNotice() Class { return Class{class: 3} }

// ClassVisitor is told which class it is.
type ClassVisitor interface {
	VisitReturn()
	VisitDecision()
	VisitNotice()
}

// Accept tells v which class it is; the zero Class is a defect.
func (c Class) Accept(v ClassVisitor) {
	c.known("custody.Class.Accept")
	switch c.class {
	case 1:
		v.VisitReturn()
	case 2:
		v.VisitDecision()
	default:
		v.VisitNotice()
	}
}

// AtOnce says whether the signal goes to its party as soon as it is gathered: work handed back and a decision never
// wait behind the routine spacing, batching or cooldown that keeps notices from waking the party one by one, and they
// take the notices held for the same party with them. The zero Class is a defect.
func (c Class) AtOnce() bool {
	c.known("custody.Class.AtOnce")
	return c != ClassNotice()
}

// known raises a defect when c is not one of the three classes; where names the method it was handed to.
func (c Class) known(where string) {
	if c.class < 1 || c.class > 3 {
		defect.Raise(where, "the zero Class")
	}
}
