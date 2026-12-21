package acceptlanding

import (
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
)

// TurnHasStructuredHandoff reports whether the attributed turn performed a
// verified structural handoff action: a successful agent_transfer, a
// todo_update with transfer_supervision, or an agent_send with a handoff
// object. Folded tool calls are inspected at their inner call.
func TurnHasStructuredHandoff(items []proto.Item) bool {
	succeeded := map[string]bool{}
	for _, it := range items {
		name, input := it.ToolName, it.ToolInput
		if inner, args, ok := compat.FoldInnerCall(name, input); ok {
			name, input = inner, args
		}
		if i := strings.LastIndex(name, "__"); i >= 0 {
			name = name[i+2:]
		}
		switch name {
		case "agent_transfer":
			if it.Kind == proto.KindToolUse && it.ToolUseID != "" {
				succeeded[it.ToolUseID] = true
			}
		case "todo_update":
			var a struct {
				TransferSupervision bool `json:"transfer_supervision"`
			}
			if json.Unmarshal(input, &a) == nil && a.TransferSupervision && it.ToolUseID != "" {
				succeeded[it.ToolUseID] = true
			}
		case "agent_send":
			var a struct {
				Handoff json.RawMessage `json:"handoff"`
			}
			if json.Unmarshal(input, &a) == nil && len(a.Handoff) > 0 && string(a.Handoff) != "null" && it.ToolUseID != "" {
				succeeded[it.ToolUseID] = true
			}
		}
		if it.Kind == proto.KindToolResult && !it.IsError && succeeded[it.ToolUseID] {
			return true
		}
	}
	return false
}
