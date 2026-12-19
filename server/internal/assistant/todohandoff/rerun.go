package todohandoff

import (
	"strings"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// CompleteOriginalInput returns the exact archived opening only if it is a complete owner input.
func CompleteOriginalInput(items []proto.Item, clearFloor int) string {
	if len(items) == 0 || clearFloor > 1 {
		return ""
	}
	item := items[0]
	if item.Seq != 1 || item.Role != "user" || item.Kind != proto.KindText || item.Queued || item.Withdrawn ||
		item.FullSize != 0 || item.Stored != nil || item.From != "" || item.Injected != nil || prompts.ItemSource(item) != nil {
		return ""
	}
	if len(items) > 1 {
		next := items[1]
		if next.Seq == 2 && next.Role == "user" && (next.Kind == proto.KindText || next.Kind == proto.KindImage) {
			return "" // the opening may contain more than one input item
		}
	}
	text := strings.TrimSpace(item.Text)
	if text == "" {
		return ""
	}
	return item.Text
}
