package urgentcall

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// TestUrgentCallOwnerQuote: owner_asked counts only the owner's own words in the conversation: not the assistant's, not
// a message forwarded in or from someone in a group, not one older than a week (the root's urgent_call_test.go: not a
// few characters).
func TestUrgentCallOwnerQuote(t *testing.T) {
	now := time.Now()
	quote := "部署出问题就打给我"
	for _, c := range []struct {
		name  string
		item  proto.Item
		quote string
		want  bool
	}{
		{"owner's words", proto.Item{Role: "user", Kind: proto.KindText, Text: "今晚上线，部署出问题就打给我", TS: now.Add(-time.Hour)}, quote, true},
		{"spacing differs", proto.Item{Role: "user", Kind: proto.KindText, Text: "部署出问题就  打给我", TS: now}, "部署出问题就 打给我", true},
		{"assistant's words", proto.Item{Role: "assistant", Kind: proto.KindText, Text: quote, TS: now}, quote, false},
		{"forwarded", proto.Item{Role: "user", Kind: proto.KindText, Text: quote, TS: now, Source: &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "x"}}, quote, false},
		{"someone in a group", proto.Item{Role: "user", Kind: proto.KindText, Text: quote, TS: now, From: "Ann"}, quote, false},
		{"older than a week", proto.Item{Role: "user", Kind: proto.KindText, Text: quote, TS: now.Add(-8 * 24 * time.Hour)}, quote, false},
		{"not said", proto.Item{Role: "user", Kind: proto.KindText, Text: "今晚上线", TS: now}, quote, false},
	} {
		if got := ownerWrote([]proto.Item{c.item}, c.quote, now); got != c.want {
			t.Errorf("%s: ownerWrote = %v, want %v", c.name, got, c.want)
		}
	}
}
