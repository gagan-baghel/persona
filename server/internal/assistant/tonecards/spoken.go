package tonecards

import (
	"context"

	"github.com/nwverse/persona/server/internal/proto"
)

// Which tone card a conversation's prompt carries, so that what it writes and sends as the owner can say in the
// sent-as-user ledger which card it was written with (tone_card, docs/extensions/connectors.md "Sent as the user"). It
// is noted where the manager puts the block into the prompt (SessionBlock for the slot and the live snapshot, Spoke for
// a first message the caller built), never resolved again when the send is recorded: a binding changed in between does
// not change what the text was written with. It is kept in memory: a restart forgets it until the conversation's next
// message gives it its card again, and a send meanwhile records none. A start has no id while its prompt is built: its
// card is held for it (Starting) and noted under the id the start returns (Started).

// spokenMost bounds how many conversations' cards are kept; past it the one noted longest ago goes.
const spokenMost = 4096

// spoken is the card one conversation's prompt carries and when that was noted (tick: the component's count).
type spoken struct {
	card proto.ToneCardRef
	tick uint64
}

// Spoke notes that conversation id's prompt now carries card (none: no card), as a first message the caller built does
// (the AI twin's). A conversation "" (a start that has none yet) is not noted: Starting holds a start's card.
func (c *Component) Spoke(id string, card proto.ToneCardRef) {
	if c == nil || id == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if card == (proto.ToneCardRef{}) {
		delete(c.spoken, id)
		return
	}
	if c.spoken == nil {
		c.spoken = map[string]spoken{}
	}
	if _, ok := c.spoken[id]; !ok && len(c.spoken) >= spokenMost {
		oldest, at := "", uint64(0)
		for k, v := range c.spoken {
			if oldest == "" || v.tick < at {
				oldest, at = k, v.tick
			}
		}
		delete(c.spoken, oldest)
	}
	c.ticks++
	c.spoken[id] = spoken{card: card, tick: c.ticks}
}

// Spoken is the card conversation id's prompt carries as last noted (Spoke, SessionBlock): the card a message it writes
// now is written with. None when it carries none, or nothing was noted since the manager started.
func (c *Component) Spoken(id string) proto.ToneCardRef {
	if c == nil {
		return proto.ToneCardRef{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.spoken[id].card
}

// SpokenOr is Spoken(id), or card when that is none: the AI twin's first message's card, persisted with its item, which
// it writes with while no override rides its slot, also after a restart forgot what its prompt carries.
func (c *Component) SpokenOr(id string, card proto.ToneCardRef) proto.ToneCardRef {
	if got := c.Spoken(id); got != (proto.ToneCardRef{}) {
		return got
	}
	return card
}

// note notes card for session s when the block SessionBlock returns goes into its prompt: always for its slot, and for
// its live snapshot only where the owner reads it (ownerFacing: the snapshot carries the card there and nowhere else).
// A start's card ("" while it has no id) goes to the start ctx holds (Starting), if any.
func (c *Component) note(ctx context.Context, s Session, card proto.ToneCardRef, ownerFacing bool) {
	if !s.slot && !(s.snapshot && ownerFacing) {
		return
	}
	if st, _ := ctx.Value(startKey{}).(*Start); s.id == "" && st != nil {
		c.mu.Lock()
		held := !st.done
		if held {
			st.card, st.noted = card, true
		}
		c.mu.Unlock()
		if held {
			c.Spoke(st.chosen, card)
		}
		return
	}
	c.Spoke(s.id, card)
}

// Start is one start's card, held from when its first message's prompt is built (it has no conversation id yet) until
// the start returns the id it made (Started). A start under an id the manager chose (new_session_id) is noted under
// that id at once as well: the conversation's first tool calls can come before the start returns.
type Start struct {
	chosen      string
	card        proto.ToneCardRef
	noted, done bool
}

// startKey keys the start a ctx holds (Starting).
type startKey struct{}

// Starting is ctx for one start under chosen, the id the manager chose for it ("" when the node picks it): the card
// SessionBlock notes for the start's prompt is held in the Start it returns, for Started.
func (c *Component) Starting(ctx context.Context, chosen string) (context.Context, *Start) {
	st := &Start{chosen: chosen}
	return context.WithValue(ctx, startKey{}, st), st
}

// Started notes start st's card for conversation id, the one it made ("" when it failed). What it noted under the id
// the manager chose is taken back when that is not the one made. Once started, st holds nothing more.
func (c *Component) Started(st *Start, id string) {
	if c == nil || st == nil {
		return
	}
	c.mu.Lock()
	ran := st.noted && !st.done
	st.done = true
	c.mu.Unlock()
	if !ran {
		return
	}
	if st.chosen != id {
		c.Spoke(st.chosen, proto.ToneCardRef{})
	}
	c.Spoke(id, st.card)
}
