package custody

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Seat is where a conversation sits in its space: an ordinary member conversation, or the space's lead, which
// supervises every conversation and every agent in the space. It is comparable. The zero Seat is no seat; only its
// constructors make one, and every function handed it raises a defect.
type Seat struct{ seat uint8 }

// SeatMember is an ordinary conversation of a space: it answers only for the agents it started itself.
func SeatMember() Seat { return Seat{seat: 1} }

// SeatLead is a space's supervising conversation: it answers for every conversation's agents in its space.
func SeatLead() Seat { return Seat{seat: 2} }

// SeatVisitor is told which seat it is.
type SeatVisitor interface {
	VisitMember()
	VisitLead()
}

// Accept tells v which seat it is; the zero Seat is a defect.
func (x Seat) Accept(v SeatVisitor) {
	switch x.seat {
	case 1:
		v.VisitMember()
	case 2:
		v.VisitLead()
	default:
		defect.Raise("custody.Seat.Accept", "the zero Seat")
	}
}

// Room is one conversation's place in a space: the conversation, its space and its seat there. A conversation with no
// Room is in no space (the main conversation, or a conversation outside every space). The zero Room is no room;
// NewRoom never makes one, and NewLedger raises a defect on it.
type Room struct {
	conversation ConversationID
	space        SpaceID
	seat         Seat
}

// NewRoom is conversation's seat in space; a zero part is a defect.
func NewRoom(conversation ConversationID, space SpaceID, seat Seat) Room {
	var noConversationID ConversationID
	var noSpaceID SpaceID
	var noSeat Seat
	switch {
	case conversation == noConversationID:
		defect.Raise("custody.NewRoom", "the zero ConversationID")
	case space == noSpaceID:
		defect.Raise("custody.NewRoom", "the zero SpaceID")
	case seat == noSeat:
		defect.Raise("custody.NewRoom", "the zero Seat")
	}
	return Room{conversation: conversation, space: space, seat: seat}
}
