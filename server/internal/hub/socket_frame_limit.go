package hub

import (
	"encoding/json"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

const featureSnapshotPages = "ws_snapshot_pages_v1"
const socketFrameBytes = 4 << 20

func (c *client) boundedSocketFrame(frame []byte) []byte {
	if len(frame) <= socketFrameBytes || !c.urlFeatures[featureSnapshotPages] {
		return frame
	}
	var meta struct {
		Type      string            `json:"type"`
		MachineID wireids.MachineID `json:"machine_id"`
		SessionID wireids.SessionID `json:"session_id"`
		EventSeq  int64             `json:"event_seq"`
	}
	hint := proto.NewSocketRecoveryHint(proto.SocketFrameUnavailable)
	if err := json.Unmarshal(frame, &meta); err == nil {
		switch meta.Type {
		case "items", "item_delta", "delta", "revs":
			hint.Code = proto.SocketItemsPageRequired
		case "machines", "sessions", "sessions_delta", "sessions_list", "session":
			hint.Code = proto.SocketSessionsPageRequired
		case "hello":
			hint.Code = proto.SocketHelloTooLarge
		}
		if meta.MachineID != "" && len(meta.MachineID) <= 1024 {
			hint.MachineID = meta.MachineID
			if len(meta.SessionID) <= 4096 {
				hint.SessionID = meta.SessionID
			}
		}
		if meta.EventSeq > 0 {
			hint.EventSeq = meta.EventSeq
		}
	}
	encoded, _ := json.Marshal(hint)
	return encoded
}
