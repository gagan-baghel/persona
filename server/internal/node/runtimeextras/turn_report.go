package runtimeextras

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// TurnInput is the message an input to a conversation carries, as its send named it: its client_msg_id and its
// relay once_id (either may be empty). The node names it in its report of the turn that runs the input
// (nodeproto.EventSessionTurn), so the manager can give that turn the message's external-data mark.
type TurnInput struct {
	clientMsgID string
	onceID      assistantwire.RelayOnceID
	opens       bool // written while the process was idle: the turn it starts is its own
}

// InputOf is the message of a send whose ctx carries the relay once_id (WithOnceID) and whose client_msg_id is
// clientMsgID.
func InputOf(ctx context.Context, clientMsgID string) TurnInput {
	return TurnInput{clientMsgID: clientMsgID, onceID: OnceIDFrom(ctx)}
}

// TurnReport is a session.turn event (nodeproto.EventSessionTurn): the turn of a conversation runs a message, one it
// opens or (joined) the one running, or (ended) the turn ended.
type TurnReport struct {
	session       string
	in            TurnInput
	joined, ended bool
}

// MarshalJSON writes r as the event's params: {session_id, client_msg_id?, once_id?, joined?, ended?}.
func (r TurnReport) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		SessionID   string `json:"session_id"`
		ClientMsgID string `json:"client_msg_id,omitempty"`
		OnceID      string `json:"once_id,omitempty"`
		Joined      bool   `json:"joined,omitempty"`
		Ended       bool   `json:"ended,omitempty"`
	}{r.session, r.in.clientMsgID, string(r.in.onceID), r.joined, r.ended})
}

// Written is in written while the process was idle (when idle), or into a running turn.
func (in TurnInput) Written(idle bool) TurnInput {
	in.opens = idle
	return in
}

// Started reports that session's turn runs in, started while a turn runs (busy) or none does: the running turn took
// it in when it was written into that turn; otherwise it opens a turn of its own.
func (in TurnInput) Started(session string, busy bool) TurnReport {
	return TurnReport{session: session, in: in, joined: busy && !in.opens}
}

// TurnEnded reports that session's turn ended.
func TurnEnded(session string) TurnReport { return TurnReport{session: session, ended: true} }

// Send tells the manager on peer of r (nil: the node has no manager to tell).
func (r TurnReport) Send(peer *rpc.Peer) {
	if peer != nil {
		_ = peer.Notify(nodeproto.EventSessionTurn, r)
	}
}
