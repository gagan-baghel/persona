package cardpolicy

import (
	"strings"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// CardWakeTurns reads the exact automated input and its output. Never treat a
// queued input, a user quote or output from the next turn as this wake's work.
// The returned map keys each logical relay id by the items of that turn.
func CardWakeTurns(items []proto.Item) map[string][]proto.Item {
	out := make(map[string][]proto.Item)
	start, id := 0, ""
	for i, item := range items {
		input := item.Role == "user" && item.ToolUseID == "" &&
			(item.Kind == proto.KindText || item.Kind == proto.KindImage)
		if !input && !item.Wake {
			continue
		}
		if id != "" && i > start {
			out[id] = items[start:i]
		}
		start, id = i+1, ""
		logicalRelay := strings.HasPrefix(item.ClientMsgID, proto.SegmentOnceIDPrefix+"relay-")
		if input && !item.Queued && (item.ClientMsgID == "" || logicalRelay) {
			id = prompts.RelayMessageID(item.Text)
		}
	}
	if id != "" && (start < len(items) || out[id] == nil) {
		out[id] = items[start:]
	}
	return out
}
