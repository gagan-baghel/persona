package custody

import "github.com/nwverse/persona/server/internal/agentref"

// Level is one rung of the chain a dispatched agent's cards climb: an agent that started it, the conversation that
// dispatched it, the lead of that conversation's space, or the main conversation. The zero Level is nil; only Resolve
// makes one.
type Level interface {
	Accept(v LevelVisitor)
	holds(caller Party) bool
}

// LevelVisitor is told which level it is, with what it holds.
type LevelVisitor interface {
	VisitAgent(agent agentref.Ref)
	VisitSession(conversation ConversationID)
	VisitLead(conversation ConversationID)
	VisitMain(conversation ConversationID)
}

// levelAgent is an agent that started the next level down (one agent dispatching another).
type levelAgent struct{ agent agentref.Ref }

// levelSession is the conversation that dispatched the agent, when it is neither its space's lead nor main.
type levelSession struct{ conversation ConversationID }

// levelLead is the supervising conversation of the dispatching conversation's space.
type levelLead struct{ conversation ConversationID }

// levelMain is the main conversation, always the top of a chain.
type levelMain struct{ conversation ConversationID }

func (x levelAgent) Accept(v LevelVisitor)   { v.VisitAgent(x.agent) }
func (x levelSession) Accept(v LevelVisitor) { v.VisitSession(x.conversation) }
func (x levelLead) Accept(v LevelVisitor)    { v.VisitLead(x.conversation) }
func (x levelMain) Accept(v LevelVisitor)    { v.VisitMain(x.conversation) }

func (x levelAgent) holds(caller Party) bool { return caller == Party(partyAgent{agent: x.agent}) }
func (x levelSession) holds(caller Party) bool {
	return caller == Party(partyConversation{conversation: x.conversation})
}
func (x levelLead) holds(caller Party) bool {
	return caller == Party(partyConversation{conversation: x.conversation})
}
func (x levelMain) holds(caller Party) bool {
	return caller == Party(partyConversation{conversation: x.conversation})
}
