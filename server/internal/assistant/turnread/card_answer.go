package turnread

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
)

// These outcomes describe what a settled turn did with an owner's card answer.
const (
	CardAnswerHandled = iota
	CardAnswerNoReply
	CardAnswerReadOnly
	CardAnswerReplyError
)

// An arbitrary owner choice may be carried out by a native tool or an
// extension. A potentially state-changing call makes replay unsafe even
// when the transcript did not receive its result.
func cardAnswerAttempted(items []proto.Item) bool {
	for _, item := range items {
		if item.Kind != proto.KindToolUse {
			continue
		}
		name := item.ToolName
		if inner, _, ok := compat.FoldInnerCall(name, item.ToolInput); ok && inner == "supervision_finish" {
			continue
		}
		if persona, ok := compat.PersonaMCPTool(name); ok {
			name = persona
		}
		name = strings.ToLower(name)
		switch name {
		case "read", "glob", "grep", "websearch", "webfetch", "conversation_read", "conversations_list",
			"agent_read", "agents_list", "task_get", "task_list", "todo_get", "todo_list", "todos_list", "interaction_list",
			"supervision_finish", "todowrite", "update_plan", "toolsearch", "tool_search":
			continue
		default:
			return true
		}
	}
	return false
}

// ClassifyCardAnswerTurn decides whether the turn started by an owner's card
// answer has already settled it. Either a potentially state-changing tool call
// (replaying it risks repeating a side effect) or a substantive written
// assistant reply after the last tool call settles the answer.
//
// When unsettled, the returned reason explains why in user-facing escalation
// copy: a failed/cut-off/refused reply, read-only tools with no written reply,
// or no reply at all (empty output, placeholders, thinking/narration only).
func ClassifyCardAnswerTurn(items []proto.Item) int {
	if cardAnswerAttempted(items) {
		return CardAnswerHandled
	}
	hasReadOnlyTool := false
	for _, item := range items {
		if item.Kind == proto.KindToolUse {
			hasReadOnlyTool = true
			break
		}
	}
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Kind == proto.KindToolUse || it.Kind == proto.KindToolResult {
			break
		}
		if it.Role != "assistant" || it.Narration || it.CodexHeartbeatQuiet {
			continue
		}
		if it.Kind == proto.KindThinking && it.FullSize == 0 && channel.Placeholder(it.Text) {
			break
		}
		if it.Kind != proto.KindText {
			continue
		}
		if it.IsError || it.ModelRefusal != nil {
			return CardAnswerReplyError
		}
		text := strings.TrimSpace(it.Text)
		if text == "" {
			continue
		}
		if assistantwire.CutOff(text) {
			return CardAnswerReplyError
		}
		if it.FullSize == 0 && channel.Placeholder(text) {
			break
		}
		return CardAnswerHandled
	}
	if hasReadOnlyTool {
		return CardAnswerReadOnly
	}
	return CardAnswerNoReply
}
