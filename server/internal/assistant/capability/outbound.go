package capability

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Outbound says whether a session may send outside: push, mail, merge or write through an outside service. It stands
// beside the level, not on it: workspace and full have it on by default, and a session never has it on when the party
// that started it has it off. It is comparable. The zero Outbound is no switch; only its constructors make one, and
// every method raises a defect on it.
type Outbound struct{ outbound uint8 }

// OutboundOn may send outside.
func OutboundOn() Outbound { return Outbound{outbound: 1} }

// OutboundOff sends nothing outside.
func OutboundOff() Outbound { return Outbound{outbound: 2} }

// OutboundVisitor is told whether the switch is on.
type OutboundVisitor interface {
	VisitOn()
	VisitOff()
}

// Accept tells v whether the switch is on; the zero Outbound is a defect.
func (o Outbound) Accept(v OutboundVisitor) {
	switch o.outbound {
	case 1:
		v.VisitOn()
	case 2:
		v.VisitOff()
	default:
		defect.Raise("capability.Outbound.Accept", "the zero Outbound")
	}
}

// Within says whether o is allowed under ceiling: off always is, on only under on. The zero Outbound on either side is
// a defect.
func (o Outbound) Within(ceiling Outbound) bool {
	o.known("capability.Outbound.Within")
	ceiling.known("capability.Outbound.Within")
	return o == OutboundOff() || ceiling == OutboundOn()
}

// known raises a defect when o is the zero Outbound; where names the function it was handed to.
func (o Outbound) known(where string) {
	if o.outbound == 0 {
		defect.Raise(where, "the zero Outbound")
	}
}
