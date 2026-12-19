package schedule

import (
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestSourceMainReplyEndsAtAnotherRequest(t *testing.T) {
	launch := []proto.Item{
		{Seq: 2, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "tool_check"},
		{Seq: 3, Role: "user", Kind: proto.KindToolResult, ToolUseID: "tool_check", Text: "Command running in background with ID: check1."},
	}
	other := []proto.Item{
		{Seq: 6, Role: "user", Kind: proto.KindText, Text: "Other request"},
		{Seq: 7, Role: "assistant", Kind: proto.KindText, Text: "Other answer"},
		{ID: "other_end", Seq: 8, Kind: TurnDurationKind},
	}
	interim := []proto.Item{
		{Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "Interim."},
		{ID: "interim_end", Seq: 5, Kind: TurnDurationKind},
	}
	wake := []proto.Item{
		{Seq: 9, Kind: proto.KindNotice, Wake: true, Task: &proto.TaskNote{TaskID: "check1", Status: "completed"}},
		{Seq: 10, Role: "assistant", Kind: proto.KindText, Text: "Continuation."},
		{ID: "wake_end", Seq: 11, Kind: TurnDurationKind},
	}
	cases := []struct {
		name  string
		items []proto.Item
		held  int
		want  string
	}{
		{"the handoff's wake after another request", slices.Concat(launch, interim, other, wake), -1, "Interim."},
		{"background that never reports", slices.Concat(launch, interim, other), -1, "Interim."},
		{"a held run", slices.Concat(launch, interim, other), 5, "Interim."},
		{"a request taken before any words", slices.Concat(launch, other, wake), -1, ""},
		{"a picture sent before any words", slices.Concat(launch, []proto.Item{{Seq: 6, Role: "user", Kind: proto.KindImage}}, interim), -1, ""},
	}
	for _, c := range cases {
		reply, wait := SourceMainReplyItems(c.items, c.held, false, time.Minute)
		var got string
		if len(reply) == 1 {
			got = reply[0].Text
		}
		if len(reply) > 1 || got != c.want || wait != 0 {
			t.Errorf("%s: got %v with wait %s, want %q at once", c.name, reply, wait, c.want)
		}
	}
}

func TestSourceMainReplyReadsToolLines(t *testing.T) {
	// A call's result and the picture it returns are user lines in a transcript, not requests.
	items := []proto.Item{
		{Seq: 2, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "shot"},
		{Seq: 3, Role: "user", Kind: proto.KindToolResult, ToolUseID: "shot", Text: "Screenshot taken"},
		{Seq: 4, Role: "user", Kind: proto.KindImage, ToolUseID: "shot"},
		{Seq: 5, Role: "assistant", Kind: proto.KindText, Text: "The page renders."},
		{ID: "end", Seq: 6, Kind: TurnDurationKind},
	}
	if reply, wait := SourceMainReplyItems(items, -1, false, time.Minute); len(reply) != 1 || reply[0].Text != "The page renders." || wait != 0 {
		t.Fatalf("tool lines: got %v with wait %s", reply, wait)
	}
	// A Monitor reports events, not an end: the answer does not wait for it.
	items = []proto.Item{
		{Seq: 2, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "watch"},
		{Seq: 3, Role: "user", Kind: proto.KindToolResult, ToolUseID: "watch", Text: "Monitor started (task m1, expires in 30m unless stopped)"},
		{Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "Watching the deploy."},
		{ID: "end", Seq: 5, Kind: TurnDurationKind},
	}
	if reply, wait := SourceMainReplyItems(items, -1, false, time.Minute); len(reply) != 1 || reply[0].Text != "Watching the deploy." || wait != 0 {
		t.Fatalf("a Monitor: got %v with wait %s", reply, wait)
	}
}
