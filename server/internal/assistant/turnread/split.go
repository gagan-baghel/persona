package turnread

import (
	"github.com/nwverse/persona/server/internal/proto"
	"strings"
)

// SplitLastTurn splits items at the last turn's prompt (the last user message not queued, as the node counts turns):
// all of them are the last turn when no prompt is among them.
func SplitLastTurn(items []proto.Item) (earlier, last []proto.Item) {
	for i := len(items) - 1; i > 0; i-- {
		if it := items[i]; it.Role == "user" && it.Kind == proto.KindText && !it.Queued && strings.TrimSpace(it.Text) != "" {
			return items[:i], items[i:]
		}
	}
	return nil, items
}
