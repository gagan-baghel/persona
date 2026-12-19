package prompts

import (
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestConversationTopicOrganizationGoldens(t *testing.T) {
	for _, tc := range []struct{ language, golden string }{
		{language: "en", golden: "en"},
		{language: "English", golden: "en"},
		{language: "zh-Hans", golden: "zh-Hans"},
		{language: "", golden: "zh-Hans"},
		{language: "ja", golden: "ja"},
		{language: "日本語", golden: "ja"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/conversation_topic_organization." + tc.golden + ".golden")
			if err != nil {
				t.Fatal(err)
			}
			got := RenderConversationTopicOrganization(ConversationTopicOrganization{Language: tc.language, ProgressLimit: assistantwire.ConversationTopicOrganizerProseTopicsMax})
			if want := strings.TrimSuffix(string(raw), "\n"); got != want {
				t.Fatalf("prompt differs from golden:\n%s\nwant:\n%s", got, want)
			}
			if strings.Contains(got, "<persona-context>") {
				t.Fatal("the background organizer must not inject conversation context")
			}
		})
	}
}
