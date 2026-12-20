package runtimeextras

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
}

// InputOf is the message of a send whose ctx carries the relay once_id (WithOnceID) and whose client_msg_id is
// clientMsgID.
func InputOf(ctx context.Context, clientMsgID string) TurnInput {
	return InputNamed(clientMsgID, OnceIDFrom(ctx))
}

// InputNamed is the message a send names clientMsgID and onceID.
func InputNamed(clientMsgID string, onceID assistantwire.RelayOnceID) TurnInput {
	return TurnInput{clientMsgID: clientMsgID, onceID: onceID}
}

// TurnState is which turn a conversation's process runs, as the reader of its output sees it, in the order the
// process prints its lines: a turn opens with the first message the process starts after its last turn's result (or a
// start of its own), and every message it starts before the next result is taken into that turn. When a message was
// written plays no part: one written in the gap after a result, while the next queued message opens its turn, is
// taken into that turn. Each process numbers its turns under an id of its own, so the manager tells a turn's report
// from an earlier turn's and from another process's of the same conversation. The zero TurnState has no turn open.
type TurnState struct {
	process string
	seq     uint64
	open    bool
}

// Started is the report of the turn that runs in, which the process started in session: the open turn takes it in,
// or it opens the next one.
func (t *TurnState) Started(session string, in TurnInput) TurnReport {
	joined := t.open
	t.Began()
	return TurnReport{session: session, in: in, process: t.process, turn: t.seq, joined: joined}
}

// Began notes that the process works on a turn, one it may have started with no message of the node's (a finished
// background task's report): a message it starts before the next result is taken into that turn.
func (t *TurnState) Began() {
	if t.open {
		return
	}
	if t.process == "" {
		var b [8]byte
		_, _ = rand.Read(b[:])
		t.process = hex.EncodeToString(b[:])
	}
	t.seq, t.open = t.seq+1, true
}

// Ended ends the turn the process ran (its result, not one it recovers from) and is the report of that end in
// session: the open turn's, or, when the reader saw none open (one that began before it read the process), an end
// that numbers no turn, by which the manager ends none.
func (t *TurnState) Ended(session string) TurnReport {
	r := TurnReport{session: session, ended: true}
	if t.open {
		r.process, r.turn = t.process, t.seq
	}
	t.open = false
	return r
}

// TurnReport is a session.turn event (nodeproto.EventSessionTurn): the numbered turn of a conversation's process
// runs a message, one it opens or (joined) the one running, or (ended) the turn ended; or (held) a message the node
// held behind a turn goes in now; or (queued) a message sent waits behind the running turn.
type TurnReport struct {
	session                     string
	in                          TurnInput
	process                     string
	turn                        uint64
	joined, ended, held, queued bool
}

// HeldInput reports that the node writes in into session now, after holding it behind a turn (and a compaction): the
// next turn start there is its own.
func HeldInput(session string, in TurnInput) TurnReport {
	return TurnReport{session: session, in: in, held: true}
}

// QueuedInput reports that the runtime of session took in as queued behind its running turn (session.send answered
// queued): a message sent after it runs after it.
func QueuedInput(session string, in TurnInput) TurnReport {
	return TurnReport{session: session, in: in, queued: true}
}

// QueuedAnswer tells the manager on peer of QueuedInput when a runtime answered the send of in into session queued.
func QueuedAnswer(peer *rpc.Peer, session string, in TurnInput, answer json.RawMessage, err error) {
	if err == nil && RuntimeAnswerFlag(answer, "queued") {
		QueuedInput(session, in).Send(peer)
	}
}

// MarshalJSON writes r as the event's params: {session_id, client_msg_id?, once_id?, process?, turn?, joined?,
// ended?, held?, queued?}.
func (r TurnReport) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		SessionID   string `json:"session_id"`
		ClientMsgID string `json:"client_msg_id,omitempty"`
		OnceID      string `json:"once_id,omitempty"`
		Process     string `json:"process,omitempty"`
		Turn        uint64 `json:"turn,omitempty"`
		Joined      bool   `json:"joined,omitempty"`
		Ended       bool   `json:"ended,omitempty"`
		Held        bool   `json:"held,omitempty"`
		Queued      bool   `json:"queued,omitempty"`
	}{r.session, r.in.clientMsgID, string(r.in.onceID), r.process, r.turn, r.joined, r.ended, r.held, r.queued})
}

// Send tells the manager on peer of r (nil: the node has no manager to tell).
func (r TurnReport) Send(peer *rpc.Peer) {
	if peer != nil {
		_ = peer.Notify(nodeproto.EventSessionTurn, r)
	}
}
