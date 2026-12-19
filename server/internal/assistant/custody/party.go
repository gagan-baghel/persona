package custody

import (
	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
)

// Party is the side that started an agent: an assistant conversation (the main conversation, a space's conversation,
// a lead or any other conversation) or another agent. It is comparable. The zero Party is nil; only its constructors
// make one.
type Party interface {
	Accept(v PartyVisitor)
	party()
}

// PartyVisitor is told which party it is, with what it holds.
type PartyVisitor interface {
	VisitConversation(conversation ConversationID)
	VisitAgent(agent agentref.Ref)
}

// partyConversation is an assistant conversation that started an agent.
type partyConversation struct{ conversation ConversationID }

// partyAgent is an agent that started another agent.
type partyAgent struct{ agent agentref.Ref }

// PartyConversation is the assistant conversation conversation as a party; no conversation is a defect.
func PartyConversation(conversation ConversationID) Party {
	var noConversationID ConversationID
	if conversation == noConversationID {
		defect.Raise("custody.PartyConversation", "the zero ConversationID")
	}
	return partyConversation{conversation: conversation}
}

// PartyAgent is the agent session agent as a party; the zero Ref is a defect.
func PartyAgent(agent agentref.Ref) Party {
	if !agent.IsSame(agent) { // IsSame raises the defect on the zero Ref
		defect.Raise("custody.PartyAgent", "a Ref that is not itself")
	}
	return partyAgent{agent: agent}
}

func (x partyConversation) Accept(v PartyVisitor) { v.VisitConversation(x.conversation) }
func (x partyAgent) Accept(v PartyVisitor)        { v.VisitAgent(x.agent) }
func (partyConversation) party()                  {}
func (partyAgent) party()                         {}
