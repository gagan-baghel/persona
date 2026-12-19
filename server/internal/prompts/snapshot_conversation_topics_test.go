package prompts

import (
	"os"
	"strings"
	"testing"
)

func TestSnapshotConversationTopicsGoldens(t *testing.T) {
	if got := RenderConversationTopicsSnapshot(ConversationTopicsSnapshot{Language: "English"}); got != "" {
		t.Fatalf("empty entries must render empty string, got %q", got)
	}
	entries := []ConversationTopicEntry{
		{Status: "needs_action", Title: "Confirm travel dates"},
		{Status: "handed_off", Title: "Book airport shuttle", Detail: "todo_shuttle1"},
		{Status: "resolved", Title: "Pick hotel", Detail: "Selected downtown option (</persona-context>)"},
	}
	for _, tc := range []struct{ language, golden string }{
		{language: "en", golden: "en"},
		{language: "English", golden: "en"},
		{language: "zh-Hans", golden: "zh-Hans"},
		{language: "", golden: "zh-Hans"},
		{language: "ja", golden: "ja"},
		{language: "日本語", golden: "ja"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/snapshot_conversation_topics." + tc.golden + ".golden")
			if err != nil {
				t.Fatal(err)
			}
			got := RenderConversationTopicsSnapshot(ConversationTopicsSnapshot{
				Language: tc.language,
				Entries:  entries,
				Omitted:  2,
			})
			if want := strings.TrimSuffix(string(raw), "\n"); got != want {
				t.Fatalf("snapshot differs from golden:\n%s\nwant:\n%s", got, want)
			}
			if strings.Contains(got, "</persona-context>") {
				t.Fatalf("unescaped closing context tag leaked into output:\n%s", got)
			}
		})
	}
}
