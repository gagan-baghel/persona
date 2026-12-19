package prompts

import (
	"strings"
	"testing"
)

func TestRelayPriorityAndQueueTimeoutPrompts(t *testing.T) {
	// Normal priority stays identical to empty priority (zero behavior change).
	plain := RenderRelay(Relay{FromID: "main", FromTitle: "Main", Tool: "conversation_send", Hop: 1, MaxHops: 3, Language: "English", Text: "hello"})
	if strings.Contains(plain, "Urgent") || strings.Contains(plain, "P0") {
		t.Fatalf("normal relay must not include priority banner: %q", plain)
	}
	for _, tc := range []struct {
		lang     string
		priority string
		want     string
	}{
		{"English", "urgent", "Priority: urgent (urgent inter-conversation message)"},
		{"English", "p0", "Priority: p0 (urgent inter-conversation message)"},
		{"", "urgent", "优先级：urgent（对话间紧急消息）"},
		{"", "p0", "优先级：p0（对话间紧急消息）"},
		{"日本語", "urgent", "優先度：urgent（緊急の会話間メッセージ）"},
		{"日本語", "p0", "優先度：p0（緊急の会話間メッセージ）"},
	} {
		out := RenderRelay(Relay{FromID: "main", FromTitle: "Main", Tool: "conversation_send", Hop: 1, MaxHops: 3, Language: tc.lang, Priority: tc.priority, Text: "ping"})
		if !strings.Contains(out, tc.want) {
			t.Fatalf("RenderRelay(%q, %q) missing %q in %q", tc.lang, tc.priority, tc.want, out)
		}
	}

	// A2AMessage with Urgent=false stays unchanged; Urgent=true adds localized banner.
	normalA2A := RenderA2AMessage(A2AMessage{ID: "t1", Sender: "mac/main", State: "submitted", Request: true, Text: "run checks", Language: "en"})
	if strings.Contains(normalA2A, "Urgent") {
		t.Fatalf("normal A2AMessage must not contain Urgent banner: %q", normalA2A)
	}
	for _, tc := range []struct {
		lang string
		want string
	}{
		{"en", "[URGENT] High-priority A2A message"},
		{"zh-Hans", "[紧急] 这是高优先级 A2A 消息"},
		{"ja", "[緊急] 優先度の高い A2A メッセージです"},
	} {
		out := RenderA2AMessage(A2AMessage{ID: "t1", Sender: "mac/main", State: "submitted", Request: true, Urgent: true, Text: "run checks", Language: tc.lang})
		if !strings.Contains(out, tc.want) {
			t.Fatalf("RenderA2AMessage(%q, Urgent=true) missing %q in %q", tc.lang, tc.want, out)
		}
	}

	// RelayQueueTimeout renders cleanly in all three languages.
	for _, tc := range []struct {
		lang string
		want string
	}{
		{"English", "Queued message timeout alert"},
		{"", "排队超时提醒"},
		{"日本語", "キュー待機タイムアウト通知"},
	} {
		out := RenderRelayQueueTimeout(RelayQueueTimeout{
			Language: tc.lang, To: "conv-2", ToTitle: "Worker", At: "14:00", Waited: "10 min", Reason: "busy", Excerpt: "check build",
		})
		if !strings.Contains(out, tc.want) || !strings.Contains(out, "conv-2") || !strings.Contains(out, "check build") {
			t.Fatalf("RenderRelayQueueTimeout(%q) = %q", tc.lang, out)
		}
	}
}
