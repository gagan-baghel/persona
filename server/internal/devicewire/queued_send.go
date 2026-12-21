package devicewire

import (
	"encoding/json"

	"github.com/nwverse/persona/server/internal/nodeproto"
)

// QueuedSend is the node event (nodeproto.EventSessionTurn) the hub tells the manager of for the send p (session.send's
// params) the node on machine answered queued, as a node too old to report it would not: {session_id, client_msg_id?,
// once_id?, text?, queued: true}. The manager places the input ahead of what is sent after it (assistant/autonomy/taint).
func QueuedSend(machine string, p map[string]any) NodeEvent {
	r := map[string]any{"queued": true}
	for _, k := range []string{"session_id", "client_msg_id", "once_id", "text"} {
		if v, _ := p[k].(string); v != "" {
			r[k] = v
		}
	}
	raw, _ := json.Marshal(r)
	return NodeEvent{MachineID: machine, Event: nodeproto.EventSessionTurn, Params: raw}
}
