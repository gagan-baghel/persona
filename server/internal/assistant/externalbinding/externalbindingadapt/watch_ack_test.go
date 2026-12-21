package externalbindingadapt_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/externalbinding/externalbindingadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestWatchInputAckText(t *testing.T) {
	lark := assistantwire.ExternalRef{Provider: "lark", Container: assistantwire.ExternalRefNode{Kind: "chat", ID: "oc_group"}}
	got, err := externalbindingadapt.WatchInput(assistantwire.ExternalWatchInput{
		ExternalRef: lark,
		OnMatch:     assistantwire.ExternalWatchActionNotify,
		AckText:     "  Received, I will reply soon.  ",
	})
	if err != nil || got.AckText != "Received, I will reply soon." {
		t.Fatalf("lark ack_text: %+v, %v", got, err)
	}
	feishu, err := externalbindingadapt.WatchInput(assistantwire.ExternalWatchInput{
		ExternalRef: assistantwire.ExternalRef{Provider: "Feishu"},
		OnMatch:     assistantwire.ExternalWatchActionWake,
		AckText:     "On it.",
	})
	if err != nil || feishu.AckText != "On it." || feishu.ExternalRef.Provider != "lark" {
		t.Fatalf("a Feishu alias is Lark: %+v, %v", feishu, err)
	}
	blank, err := externalbindingadapt.WatchInput(assistantwire.ExternalWatchInput{
		ExternalRef: assistantwire.ExternalRef{Provider: "mail", Channel: "work"},
		OnMatch:     assistantwire.ExternalWatchActionNotify,
		AckText:     "   ",
	})
	if err != nil || blank.AckText != "" {
		t.Fatalf("a blank ack_text is no auto-reply on any source: %+v, %v", blank, err)
	}

	for _, tc := range []struct {
		ref     assistantwire.ExternalRef
		ackText string
		want    string
	}{
		{assistantwire.ExternalRef{Provider: "mail", Channel: "work"}, "Thanks", "ack_text is only available for Lark sources"},
		{assistantwire.ExternalRef{Provider: "github", Container: assistantwire.ExternalRefNode{Kind: "repository", ID: "org/repo"}}, "Thanks", "ack_text is only available for Lark sources"},
		{lark, strings.Repeat("x", 201), "ack_text must be 1 to 200 characters"},
		{lark, "two\nlines", "ack_text must be a single line without line breaks, tabs or other control characters"},
		{lark, "a\ttab", "ack_text must be a single line without line breaks, tabs or other control characters"},
		{lark, "bad \xff byte", "ack_text must be valid UTF-8"},
		{lark, `<at user_id="all"></at> hello`, "ack_text must not contain a Lark @ mention (<at>)"},
	} {
		_, err := externalbindingadapt.WatchInput(assistantwire.ExternalWatchInput{ExternalRef: tc.ref, OnMatch: assistantwire.ExternalWatchActionNotify, AckText: tc.ackText})
		if err == nil || err.Error() != tc.want {
			t.Errorf("ack_text %q on %s: error %v, want %q", tc.ackText, tc.ref.Provider, err, tc.want)
		}
	}
}
