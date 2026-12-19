package capability

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Verdict is what Decide settles for a card: allow it, refuse it with a reason, or defer it to the card's route.
// The zero Verdict is nil; only Decide makes one.
type Verdict interface {
	Accept(v VerdictVisitor)
	verdict()
}

// VerdictVisitor is told which verdict it is, with the reason of a refusal.
type VerdictVisitor interface {
	VisitAllow()
	VisitDeny(reason Reason)
	VisitDefer()
}

// verdictAllow is a card within the session's level: it is allowed and never becomes a card.
type verdictAllow struct{}

// verdictDeny is a card past the session's level: it is refused with its reason and never becomes a card.
type verdictDeny struct{ reason Reason }

// verdictDefer is a card the level does not settle: its route decides who answers it.
type verdictDefer struct{}

func (verdictAllow) Accept(v VerdictVisitor)  { v.VisitAllow() }
func (x verdictDeny) Accept(v VerdictVisitor) { v.VisitDeny(x.reason) }
func (verdictDefer) Accept(v VerdictVisitor)  { v.VisitDefer() }
func (verdictAllow) verdict()                 {}
func (verdictDeny) verdict()                  {}
func (verdictDefer) verdict()                 {}

// Reason is why Decide refused a card: a read-only session asked to write, or to leave plan mode. It is comparable.
// The zero Reason is no reason; only Decide makes one, and Accept raises a defect on it.
type Reason struct{ reason uint8 }

// reasonReadonlyWrite is a write a read-only session asked for.
func reasonReadonlyWrite() Reason { return Reason{reason: 1} }

// reasonReadonlyPlanExit is leaving plan mode, which a read-only session never does.
func reasonReadonlyPlanExit() Reason { return Reason{reason: 2} }

// ReasonVisitor is told which reason it is.
type ReasonVisitor interface {
	VisitReadonlyWrite()
	VisitReadonlyPlanExit()
}

// Accept tells v which reason it is; the zero Reason is a defect.
func (r Reason) Accept(v ReasonVisitor) {
	switch r.reason {
	case 1:
		v.VisitReadonlyWrite()
	case 2:
		v.VisitReadonlyPlanExit()
	default:
		defect.Raise("capability.Reason.Accept", "the zero Reason")
	}
}
