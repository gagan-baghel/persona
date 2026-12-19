package custody

import (
	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Chain is the order in which a dispatched agent's cards climb, from the party nearest the agent to the main
// conversation: agents that started it, the conversation that dispatched it, its space's lead, and main. Main is
// always last and appears once; the owner is never on it. The zero Chain is no chain; Resolve never makes one, and
// every method raises a defect on it.
type Chain struct{ chain []Level }

// Resolve is the chain of child in l. An agent l holds no link for is missing (its parent is unknown: a session the
// owner started, or one older than every record); links that lead back to an agent already on the chain conflict. An
// agent whose own parent agent has no link climbs straight to main, the one conversation that answers for every agent.
func Resolve(l Ledger, child agentref.Ref) (out outcome.Of[Chain, Fail]) {
	l.known("custody.Resolve")
	parent, ok := l.parents[child]
	if !ok {
		return out.Err(missing{fail.NewAbsence(fail.NewCode("custody.agent.unowned"))})
	}
	seen := map[agentref.Ref]bool{child: true}
	var chain []Level
	for {
		switch p := parent.(type) {
		case partyConversation:
			return out.Ok(Chain{chain: l.climb(chain, p.conversation)})
		case partyAgent:
			if seen[p.agent] {
				return out.Err(conflict{fail.NewConflict(fail.NewCode("custody.chain.loop"))})
			}
			seen[p.agent] = true
			chain = append(chain, levelAgent{agent: p.agent})
			next, has := l.parents[p.agent]
			if !has {
				return out.Ok(Chain{chain: append(chain, levelMain{conversation: l.main})})
			}
			parent = next
		default:
			defect.Raise("custody.Resolve", "a Party of no known kind")
		}
	}
}

// ResolveConversation is the chain above conversation itself, for what it was handed and left waiting (a message kept
// for it without waking it that it did not read in time): the conversation, the lead of its space when it is in a
// space with one and is not that lead, and main. Main's own chain is main alone; the owner is never on it. A zero
// Ledger or conversation is a defect.
func ResolveConversation(l Ledger, conversation ConversationID) (out outcome.Of[Chain, Fail]) {
	l.known("custody.ResolveConversation")
	var noConversationID ConversationID
	if conversation == noConversationID {
		defect.Raise("custody.ResolveConversation", "the zero ConversationID")
	}
	return out.Ok(Chain{chain: l.climb(nil, conversation)})
}

// Accept tells v each level, from the one nearest the agent to main; the zero Chain is a defect.
func (c Chain) Accept(v LevelVisitor) {
	c.known("custody.Chain.Accept")
	for _, level := range c.chain {
		level.Accept(v)
	}
}

// Covers says whether caller is on c, and so answers for the agent: an agent that started it, the conversation that
// dispatched it, the lead of that conversation's space (which covers every conversation and agent in its space), or
// main. An ordinary conversation of the same space that did not dispatch the agent is not on c. A nil caller is a
// defect.
func (c Chain) Covers(caller Party) bool {
	c.known("custody.Chain.Covers")
	if caller == nil {
		defect.Raise("custody.Chain.Covers", "a nil Party")
	}
	for _, level := range c.chain {
		if level.holds(caller) {
			return true
		}
	}
	return false
}

// known raises a defect when c is the zero Chain; where names the function it was handed to.
func (c Chain) known(where string) {
	if len(c.chain) == 0 {
		defect.Raise(where, "the zero Chain")
	}
}
