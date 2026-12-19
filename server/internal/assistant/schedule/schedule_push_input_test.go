package schedule

import (
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// What a turn's items say about its answer (quietTurnItems): the turn's input, then anything of the user's after it.
func TestQuietTurnItems(t *testing.T) {
	asked := TaskMessageSource(Task{SessionID: "lead1", Title: "Patrol", Repeat: RepeatInterval, Push: PushAsked})
	patrol := proto.Item{Role: "user", Kind: proto.KindText, Text: prompts.MessageSourceText("Check the pending work", asked)}
	answer := proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Nothing new"}
	launch := []proto.Item{{Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash", ToolUseID: "tu1"},
		{Role: "user", Kind: proto.KindToolResult, ToolUseID: "tu1", Text: "Command running in background with ID: bg1."}}
	wake := func(note *proto.TaskNote) proto.Item {
		return proto.Item{Role: "user", Kind: proto.KindNotice, Text: "Background work finished", Wake: true, Task: note}
	}
	cat := func(parts ...[]proto.Item) []proto.Item {
		var out []proto.Item
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	one := func(it ...proto.Item) []proto.Item { return it }
	for _, c := range []struct {
		name  string
		items []proto.Item
		want  bool
	}{
		{"asked patrol, its answer", one(patrol, answer), true},
		{"several patrol answers", one(patrol, answer, answer), true},
		{"user text absorbed mid-turn", one(patrol, proto.Item{Role: "user", Kind: proto.KindText, Text: "MR 12 合了吗？", Queued: true}, answer), false},
		{"user image absorbed mid-turn", one(patrol, proto.Item{Role: "user", Kind: proto.KindImage, Queued: true}, answer), false},
		{"another asked run absorbed mid-turn", one(patrol, proto.Item{Role: "user", Kind: proto.KindText, Queued: true,
			Text: prompts.MessageSourceText("Daily round", asked)}, answer), true},
		{"wake by a task the patrol launched (task id)", cat(one(patrol), launch, one(answer, wake(&proto.TaskNote{TaskID: "bg1"}), answer)), true},
		{"wake by a task the patrol launched (call id)", cat(one(patrol), launch, one(answer, wake(&proto.TaskNote{ToolUseID: "tu1"}), answer)), true},
		{"wake by a task the user started earlier", one(patrol, answer, wake(&proto.TaskNote{TaskID: "user-bg"}), answer), false},
		{"user task id echoed in a patrol call's result, note with its call id", one(patrol,
			proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolName: "TaskOutput", ToolUseID: "tu-chk"},
			proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "tu-chk", Text: "<task_id>bx1</task_id><status>running</status>"},
			answer, wake(&proto.TaskNote{TaskID: "bx1", ToolUseID: "tu-user"}), answer), false},
		{"user task id echoed in a patrol call's result, note without a call id", one(patrol,
			proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolName: "TaskOutput", ToolUseID: "tu-chk"},
			proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "tu-chk", Text: "<task_id>bx1</task_id><status>running</status>"},
			answer, wake(&proto.TaskNote{TaskID: "bx1"}), answer), false},
		{"a legacy id that only prefixes the one the patrol started", one(patrol,
			proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash", ToolUseID: "tu-p"},
			proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "tu-p", Text: "Command running in background with ID: bash_12"},
			answer, wake(&proto.TaskNote{TaskID: "bash_1"}), answer), false},
		{"patrol input written, not answered yet, after the user's turn", one(
			proto.Item{Role: "user", Kind: proto.KindText, Text: "帮我看下 MR"}, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "MR 已看完。"}, patrol), false},
		{"patrol answered only with tool calls", one(patrol, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash", ToolUseID: "tu9"}), false},
		{"wake with no task (a loop firing)", one(patrol, answer, proto.Item{Role: "system", Kind: proto.KindNotice, Text: "/loop", Wake: true}, answer), false},
		{"the user's own turn", one(proto.Item{Role: "user", Kind: proto.KindText, Text: "Show me the details"}, answer), false},
		{"a source without push (older manager)", one(proto.Item{Role: "user", Kind: proto.KindText, Text: "Check",
			Source: &proto.MessageSource{Kind: proto.SourcePatrol}}, answer), false},
		{"a pasted source is the user's", one(proto.Item{Role: "user", Kind: proto.KindText, Text: prompts.ProtectUserMessage(patrol.Text)}, answer), false},
		{"no input in the page", one(answer), false},
	} {
		if got := quietTurnItems(c.items); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
