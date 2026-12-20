package meetingsession

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// DomainID is the neutral reference to the durable recording or meeting document a session mark points at.
// The zero DomainID is no link; ParseDomainID never makes one from empty text.
type DomainID struct{ domain string }

// ParseDomainID is the domain reference raw name; empty text is invalid. An empty persisted link is the zero DomainID,
// which the adapter builds directly rather than parsing.
func ParseDomainID(raw string) (out outcome.Of[DomainID, Fail]) {
	if parts := wrong(nil, raw != "", "meetingsession.domain.empty", "domain"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(DomainID{domain: raw})
}

// Wire is the domain reference as the wire carries it. Adapters only.
func (d DomainID) Wire() string { return d.domain }

// Ref is one session on one machine. It is comparable, so it keys maps. The zero Ref is no session; ParseRef never
// makes one, every method raises a defect on it, and where a session may be absent the type is opt.Option[Ref].
type Ref struct {
	machine MachineID
	session SessionID
}

// RefVisitor is told the machine and the session a Ref names.
type RefVisitor interface {
	VisitRef(machine MachineID, session SessionID)
}

// ParseRef is the session a machine id and a session id name; it reports every empty part, in order.
func ParseRef(machine, session string) (out outcome.Of[Ref, Fail]) {
	var parts []fail.Invalid
	parts = machineIDRule(parts, machine)
	parts = sessionIDRule(parts, session)
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Ref{machine: MachineID{machine: machine}, session: SessionID{session: session}})
}

// OnMachine says whether r runs on m. The zero m never matches a real reference.
func (r Ref) OnMachine(m MachineID) bool {
	r.known("meetingsession.Ref.OnMachine")
	if m == (MachineID{}) {
		defect.Raise("meetingsession.Ref.OnMachine", "the zero MachineID")
	}
	return r.machine == m
}

// IsSame says whether r and other name the same session.
func (r Ref) IsSame(other Ref) bool {
	r.known("meetingsession.Ref.IsSame")
	other.known("meetingsession.Ref.IsSame")
	return r == other
}

// Accept tells v the machine and the session.
func (r Ref) Accept(v RefVisitor) {
	r.known("meetingsession.Ref.Accept")
	v.VisitRef(r.machine, r.session)
}

// known raises a defect when r is the zero Ref, which no function takes; op names the function it was handed to.
func (r Ref) known(op string) {
	if r == (Ref{}) {
		defect.Raise(op, "the zero Ref")
	}
}
