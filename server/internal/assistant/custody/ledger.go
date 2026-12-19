package custody

import (
	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
)

// Ledger is what custody knows when it resolves a chain: the main conversation, which party answers for each agent,
// which space each conversation is in, and which conversation leads each space. The zero Ledger is no ledger; NewLedger
// never makes one, and Resolve raises a defect on it.
type Ledger struct {
	main    ConversationID
	parents map[agentref.Ref]Party
	spaces  map[ConversationID]SpaceID
	leads   map[SpaceID]ConversationID
}

// NewLedger is the ledger of main, links and rooms. Callers list the authoritative facts first: the first link for an
// agent, the first room for a conversation and the first lead room for a space win, and later ones for the same agent,
// conversation or space are ignored, so a stored custody record listed before a fact read from an older source keeps
// precedence. A zero main, link or room is a defect.
func NewLedger(main ConversationID, links []Link, rooms []Room) Ledger {
	var noConversationID ConversationID
	if main == noConversationID {
		defect.Raise("custody.NewLedger", "the zero ConversationID")
	}
	l := Ledger{
		main:    main,
		parents: make(map[agentref.Ref]Party, len(links)),
		spaces:  make(map[ConversationID]SpaceID, len(rooms)),
		leads:   map[SpaceID]ConversationID{},
	}
	for _, link := range links {
		link.known("custody.NewLedger")
		if _, had := l.parents[link.child]; !had {
			l.parents[link.child] = link.parent
		}
	}
	var noRoom Room
	for _, room := range rooms {
		if room == noRoom {
			defect.Raise("custody.NewLedger", "the zero Room")
		}
		if _, had := l.spaces[room.conversation]; !had {
			l.spaces[room.conversation] = room.space
		}
		if _, led := l.leads[room.space]; !led && room.seat == SeatLead() && room.conversation != main {
			l.leads[room.space] = room.conversation
		}
	}
	return l
}

// known raises a defect when l is the zero Ledger; where names the function it was handed to.
func (l Ledger) known(where string) {
	var noConversationID ConversationID
	if l.main == noConversationID {
		defect.Raise(where, "the zero Ledger")
	}
}

// climb appends the conversation levels above an agent started by conversation: the conversation itself, its space's
// lead when it is in a space with one, and main. A conversation that is its space's lead is one lead level; main is
// only the top.
func (l Ledger) climb(chain []Level, conversation ConversationID) []Level {
	if conversation == l.main {
		return append(chain, levelMain{conversation: conversation})
	}
	lead, led := l.leadOf(conversation)
	switch {
	case led && lead == conversation:
		chain = append(chain, levelLead{conversation: conversation})
	case led:
		chain = append(chain, levelSession{conversation: conversation}, levelLead{conversation: lead})
	default:
		chain = append(chain, levelSession{conversation: conversation})
	}
	return append(chain, levelMain{conversation: l.main})
}

// leadOf is the lead of conversation's space, and whether conversation is in a space that has one.
func (l Ledger) leadOf(conversation ConversationID) (ConversationID, bool) {
	space, in := l.spaces[conversation]
	if !in {
		return ConversationID{}, false
	}
	lead, led := l.leads[space]
	return lead, led
}
