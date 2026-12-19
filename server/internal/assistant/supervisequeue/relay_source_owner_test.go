package supervisequeue

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A relay's source says whether it carries the owner's own words. Only conversation_send / conversation_new, whose
// quote the hub verified, can set the flag; no other source does, and the rest of the source is unchanged.
func TestRelayMessageSourceOwnerQuoted(t *testing.T) {
	args := func(quoted bool) *proto.MessageSource {
		return RelayMessageSource("conversation_send", "conv-a", "Research", "", "approval-origin", "",
			"assistant_supervise", "assistant_notice", "ask_answer", "extension_event", "external_quiet",
			nil, false, false, true, quoted)
	}
	unquoted, quoted := args(false), args(true)
	if unquoted.OwnerQuoted || !quoted.OwnerQuoted {
		t.Fatalf("owner-quoted flag = %v/%v, want false/true", unquoted.OwnerQuoted, quoted.OwnerQuoted)
	}
	if quoted.Kind != proto.SourceConversation || quoted.ConversationID != "conv-a" || quoted.Title != "Research" {
		t.Fatalf("a quoted relay lost its conversation source: %+v", quoted)
	}

	// A quote never turns another tool's source into an owner-quoted one.
	for _, tool := range []string{"assistant_supervise", "assistant_notice", "extension_event", "external_quiet", "task_end"} {
		got := RelayMessageSource(tool, "conv-a", "Agent", "needs", "approval-origin", "",
			"assistant_supervise", "assistant_notice", "ask_answer", "extension_event", "external_quiet",
			[]string{"task_end"}, false, false, true, true)
		if got != nil && got.OwnerQuoted {
			t.Fatalf("tool %q reported the owner's quote: %+v", tool, got)
		}
	}
}

func TestRelayMessageSourceOwnerCardAnswer(t *testing.T) {
	for _, tc := range []struct {
		name, tool              string
		standalone, ownerAnswer bool
		wantKind                string
		wantOwnerSubscribed     bool
	}{
		{"standalone permission", "ask_answer", true, false, proto.SourceSupervision, false},
		{"owner card answer", "ask_answer", false, true, proto.SourceNotice, true},
		{"system card receipt", "ask_answer", false, false, proto.SourceNotice, false},
		{"quiet task notice", "assistant_notice", false, false, proto.SourceNotice, false},
		{"automated task follow-up", "task_end", false, false, proto.SourceNotice, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := RelayMessageSource(tc.tool, "conv-a", "Agent", "", "approval-origin", "",
				"assistant_supervise", "assistant_notice", "ask_answer", "extension_event", "external_quiet",
				[]string{"task_end"}, tc.standalone, tc.ownerAnswer, true, true)
			if got == nil || got.Kind != tc.wantKind || got.OwnerQuoted || got.OwnerSubscribed != tc.wantOwnerSubscribed {
				t.Fatalf("source = %+v, want kind %q, owner subscribed %v, no quote", got, tc.wantKind, tc.wantOwnerSubscribed)
			}
		})
	}
}

// A conversation_new relay carries the flag too: it is the other tool whose quote the hub verifies.
func TestRelayMessageSourceOwnerQuotedConversationNew(t *testing.T) {
	got := RelayMessageSource("conversation_new", "conv-a", "Research", "", "approval-origin", "",
		"assistant_supervise", "assistant_notice", "ask_answer", "extension_event", "external_quiet",
		nil, false, false, true, true)
	if got == nil || got.Kind != proto.SourceConversation || !got.OwnerQuoted {
		t.Fatalf("conversation_new source = %+v, want a quoted conversation source", got)
	}
}
