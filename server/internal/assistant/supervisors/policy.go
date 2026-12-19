package supervisors

import (
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Space names a jurisdiction. The zero Space is the main space.
type Space struct{ space string }

func ParseSpace(raw string) (out outcome.Of[Space, Fail]) {
	if raw != strings.TrimSpace(raw) {
		return out.Err(invalidParts(wrong(nil, false, "supervisors.space.invalid", "space")))
	}
	return out.Ok(Space{space: raw})
}

// ParsePlacement refuses any machine or external binding for a space seat.
func ParsePlacement(slug, machine string, external bool) (out outcome.Of[Space, Fail]) {
	if slug != "" && (machine != "" || external) {
		return out.Err(invalidParts(wrong(nil, false, "supervisors.space.bound", "space")))
	}
	return ParseSpace(slug)
}

// Wire is the slug stored by the adapter.
func (s Space) Wire() string { return s.space }

// Role is a participant's authority. The zero Role is unauthorized.
type Role struct{ role uint8 }

func RoleMain() Role       { return Role{role: 1} }
func RoleBackground() Role { return Role{role: 2} }
func RoleLeader() Role     { return Role{role: 3} }
func RoleSide() Role       { return Role{role: 4} }

// RoleOf keeps the four existing roles. Reserved conversations cannot be promoted.
func RoleOf(self, main, background SeatConversationID, active opt.Option[Seat]) Role {
	if self != (SeatConversationID{}) {
		if self == main {
			return RoleMain()
		}
		if self == background {
			return RoleBackground()
		}
		if opt.Fold(active, func(s Seat) bool { return s.ID() == self }, func() bool { return false }) {
			return RoleLeader()
		}
	}
	return RoleSide()
}

// ValidateAssign requires a free, eligible conversation in the requested jurisdiction.
// Callers pass only conflicts, excluding an idempotent renewal of this seat.
func ValidateAssign(candidate Seat, role Role, home Space) (out outcome.Of[Seat, Fail]) {
	candidate.known("supervisors.ValidateAssign")
	valid := role == RoleSide() && home == candidate.space
	if !valid {
		return out.Err(invalidParts(wrong(nil, false, "supervisors.assignment.conflict", "candidate")))
	}
	return out.Ok(candidate)
}

// The zero Target is unclaimed work in the main space.
type Target struct {
	space              Space
	origin, supervisor SeatConversationID
}

func NewTarget(space Space, origin, supervisor SeatConversationID) Target {
	return Target{space: space, origin: origin, supervisor: supervisor}
}

// CanGovern assumes the caller has applied any explicit space privacy restriction.
func (role Role) CanGovern(self SeatConversationID, jurisdiction Space, t Target) bool {
	if self == (SeatConversationID{}) {
		return false
	}
	owned := self == t.origin || self == t.supervisor
	switch role {
	case RoleMain():
		return true
	case RoleLeader():
		if jurisdiction != (Space{}) {
			return owned || jurisdiction == t.space
		}
		return owned || (t.space == Space{} && t.supervisor == SeatConversationID{})
	case RoleSide(), RoleBackground():
		return owned
	}
	return false
}

// Chain is visited nearest first. The zero Chain is empty.
type Chain struct{ self, lead, main SeatConversationID }
type ChainVisitor interface{ VisitSeatConversationID(id SeatConversationID) }

// EscalationChain is where a card self hands up goes: self, then lead (the supervisor of self's space) when that is
// another conversation, then main. A side conversation and a direction leader in a supervised space both go through
// that space's supervisor first; main and the background supervisor go straight to main.
func EscalationChain(role Role, self, lead, main SeatConversationID) Chain {
	if role == RoleMain() || role == RoleBackground() || lead == self || lead == main {
		lead = SeatConversationID{}
	}
	if self == main {
		self = SeatConversationID{}
	}
	return Chain{self: self, lead: lead, main: main}
}

func (c Chain) Accept(v ChainVisitor) {
	for _, id := range []SeatConversationID{c.self, c.lead, c.main} {
		if id != (SeatConversationID{}) {
			v.VisitSeatConversationID(id)
		}
	}
}
