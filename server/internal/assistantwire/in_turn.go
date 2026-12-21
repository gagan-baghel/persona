package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

const (
	EventInTurn = "assistant.in_turn.pending"
	NodeInTurn  = "assistant.in_turn.pull"
)

// InTurnSignal carries no message content. Only the owning process can
// request an update after a successful tool call.
type InTurnSignal struct {
	SessionID wireids.SessionID `json:"session_id"`
	Pending   bool              `json:"pending"`
}

// InTurnQuery acknowledges a previous pull when Receipt is present.
// Used counts bytes already occupied by a permission receipt.
type InTurnQuery struct {
	SessionID wireids.SessionID `json:"session_id"`
	Used      int               `json:"used,omitempty"`
	Receipt   string            `json:"receipt,omitempty"`
}

type InTurnReply struct {
	Block   string `json:"block,omitempty"`
	Receipt string `json:"receipt,omitempty"`
	More    bool   `json:"more,omitempty"`
}
