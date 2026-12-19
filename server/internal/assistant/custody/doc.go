// Package custody says who answers for a dispatched agent: the link from each agent to the party that started it, and
// the chain its cards climb from that party to the main conversation.
//
// The chain has at most four kinds of level, in order: the agents that started it (when one agent dispatched another),
// the conversation that dispatched it, the supervising conversation of that conversation's space (only when the
// conversation is in a space with a lead and is not that lead itself), and the main conversation, which is always the
// top. The owner is never a level: cards that only the owner may answer go to the owner before the chain is consulted,
// and a card no level answers stays with the main conversation.
//
// Every signal about dispatched work has one Class, by what it asks of the party that answers for the work: it hands
// the work back (Return), it waits on a decision (Decision), or it only informs (Notice). Only a notice waits behind the
// routine spacing that keeps a party from being woken once per signal. ResolveConversation is the chain above a
// conversation itself, which a hand-off left waiting for it climbs when nobody took it up in time.
//
//persona:layer core
package custody
