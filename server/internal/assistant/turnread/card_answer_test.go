package turnread

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestClassifyCardAnswerTurn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []proto.Item
		want  int
	}{
		{
			name:  "plain_text_reply",
			items: []proto.Item{{Role: "assistant", Kind: proto.KindText, Text: "Okay, skipped."}},
			want:  CardAnswerHandled,
		},
		{
			name: "read_only_then_text",
			items: []proto.Item{
				{Role: "assistant", Kind: proto.KindToolUse, ToolName: "Read", ToolUseID: "r1"},
				{Role: "user", Kind: proto.KindToolResult, ToolUseID: "r1", Text: "ok"},
				{Role: "assistant", Kind: proto.KindText, Text: "Nothing to change."},
			},
			want: CardAnswerHandled,
		},
		{
			name:  "mutating_tool_without_text",
			items: []proto.Item{{Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash", ToolUseID: "b1"}},
			want:  CardAnswerHandled,
		},
		{
			name:  "clipped_text_starting_like_placeholder",
			items: []proto.Item{{Role: "assistant", Kind: proto.KindText, Text: "No response requested.", FullSize: 4096}},
			want:  CardAnswerHandled,
		},
		{
			name:  "empty_turn",
			items: nil,
			want:  CardAnswerNoReply,
		},
		{
			name:  "placeholder_no_response_requested",
			items: []proto.Item{{Role: "assistant", Kind: proto.KindText, Text: "No response requested."}},
			want:  CardAnswerNoReply,
		},
		{
			name:  "placeholder_no_content",
			items: []proto.Item{{Role: "assistant", Kind: proto.KindText, Text: "(no content)"}},
			want:  CardAnswerNoReply,
		},
		{
			name: "folded_thinking_placeholder_after_text",
			items: []proto.Item{
				{Role: "assistant", Kind: proto.KindText, Text: "Earlier text"},
				{Role: "assistant", Kind: proto.KindThinking, Text: "No response requested."},
			},
			want: CardAnswerNoReply,
		},
		{
			name: "narration_and_thinking_only",
			items: []proto.Item{
				{Role: "assistant", Kind: proto.KindThinking, Text: "considering"},
				{Role: "assistant", Kind: proto.KindText, Text: "Checking...", Narration: true},
				{Role: "assistant", Kind: proto.KindText, Text: "   "},
			},
			want: CardAnswerNoReply,
		},
		{
			name: "pre_tool_text_then_read_only_without_reply",
			items: []proto.Item{
				{Role: "assistant", Kind: proto.KindText, Text: "Let me check."},
				{Role: "assistant", Kind: proto.KindToolUse, ToolName: "mcp__persona__todo_list", ToolUseID: "r1"},
				{Role: "user", Kind: proto.KindToolResult, ToolUseID: "r1", Text: "[]"},
			},
			want: CardAnswerReadOnly,
		},
		{
			name: "pre_tool_text_then_task_list_without_reply",
			items: []proto.Item{
				{Role: "assistant", Kind: proto.KindText, Text: "Let me check."},
				{Role: "assistant", Kind: proto.KindToolUse, ToolName: "mcp__persona__task_list", ToolUseID: "r1"},
				{Role: "user", Kind: proto.KindToolResult, ToolUseID: "r1", Text: "[]"},
			},
			want: CardAnswerReadOnly,
		},
		{
			name: "folded_supervision_finish_then_placeholder",
			items: []proto.Item{
				{Role: "assistant", Kind: proto.KindToolUse, ToolName: "persona_tool_call", ToolUseID: "r1", ToolInput: []byte(`{"name":"supervision_finish","arguments":{"visibility":"silent"}}`)},
				{Role: "user", Kind: proto.KindToolResult, ToolUseID: "r1", Text: "ok"},
				{Role: "assistant", Kind: proto.KindText, Text: "No response requested."},
			},
			want: CardAnswerReadOnly,
		},
		{
			name:  "error_reply",
			items: []proto.Item{{Role: "assistant", Kind: proto.KindText, Text: "boom", IsError: true}},
			want:  CardAnswerReplyError,
		},
		{
			name:  "model_refusal",
			items: []proto.Item{{Role: "assistant", Kind: proto.KindText, Text: "Refused", ModelRefusal: &proto.ModelRefusal{Category: "policy"}}},
			want:  CardAnswerReplyError,
		},
		{
			name:  "cutoff_api_text",
			items: []proto.Item{{Role: "assistant", Kind: proto.KindText, Text: "Please run /login"}},
			want:  CardAnswerReplyError,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyCardAnswerTurn(tc.items); got != tc.want {
				t.Fatalf("ClassifyCardAnswerTurn() = %v, want %v", got, tc.want)
			}
		})
	}
}
