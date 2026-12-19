package prompts

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A background round runs from the user line that starts it (BackgroundRoundKind) through the replies and tool lines
// after it, up to the next user line; the owner's own lines, and Persona going on with the owner's work, start none.
func TestBackgroundRoundsFollowATranscript(t *testing.T) {
	notice := RenderTaskNotice(TaskNotice{Title: "Build", Machine: "server", State: "done", Text: "Built."})
	limit := RenderAgentLimitContinue("")
	var rounds BackgroundRounds
	for i, tt := range []struct {
		it   proto.Item
		want bool
	}{
		{proto.Item{Role: "user", Kind: proto.KindText, Text: "what is the weather", ClientMsgID: "m1"}, false},
		{proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Sunny."}, false},
		{proto.Item{Role: "user", Kind: proto.KindText, Text: "check the task", Source: &proto.MessageSource{Kind: proto.SourceSupervision}}, true},
		{proto.Item{Role: "assistant", Kind: proto.KindToolUse, Text: "tool"}, true},
		{proto.Item{Role: "user", Kind: proto.KindToolResult, Text: "result"}, true}, // a tool's result starts no round
		{proto.Item{Role: "assistant", Kind: proto.KindText, Text: "It is on track."}, true},
		{proto.Item{Role: "user", Kind: proto.KindText, Text: "run the check", Source: &proto.MessageSource{Kind: proto.SourcePatrol}}, true},
		{proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Checked."}, true},
		{proto.Item{Role: "user", Kind: proto.KindText, Text: notice}, true},
		{proto.Item{Role: "user", Kind: proto.KindText, Text: notice, Source: &proto.MessageSource{Kind: proto.SourceNotice}}, true},
		{proto.Item{Role: "user", Kind: proto.KindText, Text: RenderSupervise(Supervise{}), Source: &proto.MessageSource{Kind: proto.SourceNotice}}, true},
		{proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Noted."}, true},
		{proto.Item{Role: "user", Kind: proto.KindText, Text: notice, Source: &proto.MessageSource{Kind: proto.SourceNotice, OwnerSubscribed: true}}, false},
		{proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Here is the result you requested."}, false},
		{proto.Item{Role: "user", Kind: proto.KindText, Text: "Inbox notice", Source: &proto.MessageSource{Kind: proto.SourceNotice}}, false},
		{proto.Item{Role: "user", Kind: proto.KindText, Text: "and tomorrow?", ClientMsgID: "m2"}, false},
		{proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Rain."}, false},
		{proto.Item{Role: "user", Kind: proto.KindText, Text: limit}, false}, // going on with the owner's own work
		{proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Done."}, false},
	} {
		if got := rounds.In(tt.it); got != tt.want {
			t.Errorf("item %d (%s %s %.30q): background %v, want %v", i, tt.it.Role, tt.it.Kind, tt.it.Text, got, tt.want)
		}
	}
}
