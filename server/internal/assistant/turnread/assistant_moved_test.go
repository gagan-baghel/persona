package turnread_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/turnread"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSilentTurn(t *testing.T) {
	prompt := proto.Item{Kind: proto.KindText, Role: "user", Text: "做吧"}
	for _, c := range []struct {
		name  string
		items []proto.Item
		want  bool
	}{
		{"only the prompt", []proto.Item{prompt}, true},
		{"thinking and a blank reply", []proto.Item{prompt, {Kind: proto.KindThinking, Role: "assistant", Text: "嗯"},
			{Kind: proto.KindText, Role: "assistant", Text: "  \n"}}, true},
		{"a reply", []proto.Item{prompt, {Kind: proto.KindText, Role: "assistant", Text: "好了"}}, false},
		{"tools only", []proto.Item{prompt, {Kind: proto.KindToolUse, Role: "assistant", ToolName: "Bash"},
			{Kind: proto.KindToolResult, Role: "user", Text: "ok"}}, false},
		{"stopped by the user", []proto.Item{prompt, {Kind: proto.KindNotice, Role: "system", Text: turnread.UserStoppedNotice}}, false},
		{"nothing read", nil, false},
	} {
		if got := turnread.Silent(c.items); got != c.want {
			t.Errorf("%s: silentTurn = %v", c.name, got)
		}
	}
}

func terminalPermissionItems(at time.Time, input json.RawMessage) []proto.Item {
	return []proto.Item{
		{ID: "call#0", Seq: 10, TS: at.Add(-time.Millisecond), Role: "assistant", Kind: proto.KindToolUse,
			ToolName: "Bash", ToolUseID: "bash-call", ToolInput: input},
		{ID: "result#0", Seq: 11, TS: at.Add(2 * time.Minute), Role: "user", Kind: proto.KindToolResult,
			ToolUseID: "bash-call", IsError: true, Text: "Permission for this command was denied by a built-in Claude Code safety check, not by the user."},
	}
}

func TestTerminalPermissionWithoutIDMatchesExactCall(t *testing.T) {
	at := time.Now()
	input := json.RawMessage(`{"command":"rm -f /tmp/persona-stale-permission-test/*","description":"Remove synthetic test output"}`)
	ix := proto.Interaction{Kind: proto.IxPermission, OutwardWrite: true, ToolName: "Bash", ToolInput: input, CreatedAt: at}
	for _, tc := range []struct {
		name  string
		input json.RawMessage
		items func() []proto.Item
		want  bool
	}{
		{"built-in denial", input, func() []proto.Item { return terminalPermissionItems(at, input) }, true},
		{"equivalent JSON", json.RawMessage(`{ "description": "Remove synthetic test output", "command": "rm -f /tmp/persona-stale-permission-test/*" }`),
			func() []proto.Item { return terminalPermissionItems(at, input) }, true},
		{"still waiting", input, func() []proto.Item { return terminalPermissionItems(at, input)[:1] }, false},
		{"different input", input, func() []proto.Item {
			return terminalPermissionItems(at, json.RawMessage(`{"command":"rm -f /tmp/another-test-directory/*"}`))
		}, false},
		{"two candidate calls", input, func() []proto.Item {
			items := terminalPermissionItems(at, input)
			return append(items, proto.Item{ID: "call#1", Seq: 9, TS: at.Add(-2 * time.Millisecond), Role: "assistant", Kind: proto.KindToolUse,
				ToolName: "Bash", ToolUseID: "other-bash-call", ToolInput: input})
		}, false},
		{"old call", input, func() []proto.Item {
			return terminalPermissionItems(at.Add(-time.Minute), input)
		}, false},
		{"different tool", input, func() []proto.Item {
			items := terminalPermissionItems(at, input)
			items[0].ToolName = "Write"
			return items
		}, false},
		{"unrelated activity without the call", input, func() []proto.Item {
			return []proto.Item{{ID: "text#0", Seq: 12, TS: at.Add(time.Second), Role: "assistant", Kind: proto.KindText, Text: "Continuing."}}
		}, false},
		{"unrelated parallel result", input, func() []proto.Item {
			items := terminalPermissionItems(at, input)[:1]
			return append(items, proto.Item{ID: "result#1", Seq: 11, TS: at.Add(time.Minute), Role: "user", Kind: proto.KindToolResult, ToolUseID: "other-call"})
		}, false},
		{"activity in the calling message", input, func() []proto.Item {
			items := terminalPermissionItems(at, input)[:1]
			return append(items, proto.Item{ID: "text#0", Seq: 11, TS: at.Add(-time.Millisecond), Role: "assistant", Kind: proto.KindText, Text: "Same message."})
		}, false},
		{"missing call timestamp", input, func() []proto.Item {
			items := terminalPermissionItems(at, input)
			items[0].TS = time.Time{}
			return items
		}, false},
		{"missing input", nil, func() []proto.Item { return terminalPermissionItems(at, input) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix.ToolInput = tc.input
			if got := turnread.PlanCallFinished(ix, tc.items()); got != tc.want {
				t.Fatalf("finished = %v, want %v", got, tc.want)
			}
		})
	}
}
