package custody

import (
	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Link is one custody record: the agent session child, and the party that started it and answers for it.
// The zero Link is no link; NewLink never makes one, and NewLedger raises a defect on it.
type Link struct {
	child  agentref.Ref
	parent Party
}

// LinkVisitor is told the agent and the party that answers for it.
type LinkVisitor interface {
	VisitLink(child agentref.Ref, parent Party)
}

// NewLink is the link from child to the party that started it. An agent that names itself as its parent is refused;
// the zero Ref or a nil Party is a defect.
func NewLink(child agentref.Ref, parent Party) (out outcome.Of[Link, Fail]) {
	if parent == nil {
		defect.Raise("custody.NewLink", "a nil Party")
	}
	if !child.IsSame(child) { // IsSame raises the defect on the zero Ref
		defect.Raise("custody.NewLink", "a Ref that is not itself")
	}
	if parent == PartyAgent(child) {
		return out.Err(refused{fail.NewRefusal(fail.NewCode("custody.link.self"))})
	}
	return out.Ok(Link{child: child, parent: parent})
}

// Accept tells v the agent and its parent; the zero Link is a defect.
func (l Link) Accept(v LinkVisitor) {
	l.known("custody.Link.Accept")
	v.VisitLink(l.child, l.parent)
}

// known raises a defect when l is the zero Link; where names the function it was handed to.
func (l Link) known(where string) {
	if l.parent == nil {
		defect.Raise(where, "the zero Link")
	}
}
