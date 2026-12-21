package assistantwire

import (
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// InputQueued is EventInputQueued's params: a send into a conversation that the node answered queued (the runtime took
// the input behind its running turn), as the hub that delivered it tells the machine's manager, since a node too old to
// report it does not. It names the input as its send did: ClientMsgID, else OnceID, else (a send with neither) its Text.
// The manager takes it as the node's own report (QueuedTurn) and places the input ahead of the messages sent after it
// (assistant/autonomy/taint). An older manager ignores the event.
type InputQueued struct {
	SessionRef
	ClientMsgID wireids.ClientMsgID `json:"client_msg_id,omitempty"`
	OnceID      RelayOnceID         `json:"once_id,omitempty"`
	Text        string              `json:"text,omitempty"`
}

// QueuedInput is the InputQueued of the send p (session.send's params) into machine.
func QueuedInput(machine string, p map[string]any) InputQueued {
	q := InputQueued{SessionRef: SessionRef{MachineID: machine}}
	q.SessionID, _ = p["session_id"].(string)
	id, _ := p["client_msg_id"].(string)
	once, _ := p["once_id"].(string)
	q.ClientMsgID, q.OnceID = wireids.ClientMsgID(id), RelayOnceID(once)
	if strings.TrimSpace(id) == "" && strings.TrimSpace(once) == "" {
		q.Text, _ = p["text"].(string)
	}
	return q
}

// QueuedTurn is the hub's report raw (InputQueued) as the node event it stands for: its machine, session.turn
// (nodeproto.EventSessionTurn) and that event's params {session_id, client_msg_id?, once_id?, text?, queued: true}. One
// that cannot be read names no conversation: the manager moves nothing for it.
func QueuedTurn(raw json.RawMessage) (machine, event string, params json.RawMessage) {
	var q InputQueued
	_ = json.Unmarshal(raw, &q)
	r := map[string]any{"session_id": q.SessionID, "queued": true}
	for k, v := range map[string]string{"client_msg_id": q.ClientMsgID.String(), "once_id": string(q.OnceID), "text": q.Text} {
		if v != "" {
			r[k] = v
		}
	}
	params, _ = json.Marshal(r)
	return q.MachineID, nodeproto.EventSessionTurn, params
}
