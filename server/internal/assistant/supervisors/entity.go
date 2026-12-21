package supervisors

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Seat is one seat as supervisors knows it. The zero Seat is no seat; only NewSeat and RestoreSeat make one, and every
// method raises a defect on it.
type Seat struct {
	id    SeatConversationID
	scope Scope
	space Space
}

// NewSeat is a new seat; it refuses a part that is no value, and reports every one, in order.
func NewSeat(id SeatConversationID, scope Scope, space Space) (out outcome.Of[Seat, Fail]) {
	x := Seat{id: id, scope: scope, space: space}
	if parts := x.wrongParts(); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(x)
}

// RestoreSeat is a stored seat, from its parts: only adapters call it, and it refuses what NewSeat refuses.
func RestoreSeat(id SeatConversationID, scope Scope, space Space) (out outcome.Of[Seat, Fail]) {
	x := Seat{id: id, scope: scope, space: space}
	if parts := x.wrongParts(); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(x)
}

// wrongParts is every part of x a rule refuses, in order.
func (x Seat) wrongParts() []fail.Invalid {
	var noSeatConversationID SeatConversationID
	var noScope Scope
	var parts []fail.Invalid
	parts = wrong(parts, x.id != noSeatConversationID, "supervisors.seat.no_id", "id")
	parts = wrong(parts, x.scope != noScope, "supervisors.seat.no_scope", "scope")
	parts = wrong(parts, x.scope == noScope || (x.scope == ScopeSpace()) == (x.space != Space{}), "supervisors.seat.jurisdiction", "space")
	return parts
}

// known raises a defect when x is the zero Seat, which no function takes; op names the function it was handed to. Every
// constructor refuses a zero identity, so the identity tells.
func (x Seat) known(op string) {
	if x.id == (SeatConversationID{}) {
		defect.Raise(op, "the zero Seat")
	}
}

// ID is the seat's identity, which stores and other seats refer to it by.
func (x Seat) ID() SeatConversationID {
	x.known("supervisors.Seat.ID")
	return x.id
}

// IsSame says whether x and other are the same seat, whatever their parts.
func (x Seat) IsSame(other Seat) bool {
	x.known("supervisors.Seat.IsSame")
	other.known("supervisors.Seat.IsSame")
	return x.id == other.id
}

// SeatVisitor is told the seat's identity and parts.
type SeatVisitor interface {
	VisitSeatConversationID(id SeatConversationID)
	VisitScope(scope Scope)
	VisitSpace(space Space)
}

// Accept tells v the seat's identity and parts.
func (x Seat) Accept(v SeatVisitor) {
	x.known("supervisors.Seat.Accept")
	v.VisitSeatConversationID(x.id)
	v.VisitScope(x.scope)
	v.VisitSpace(x.space)
}
