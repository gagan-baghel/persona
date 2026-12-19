package prompts

import (
	"os"
	"strings"
	"testing"
)

func TestRoutineTopicProgressGoldens(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		t.Run(lang, func(t *testing.T) {
			path := "testdata/routine_topic_progress." + lang + ".golden"
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got := RenderBriefFacts(BriefFacts{Language: lang, Hours: 12,
				TopicProgress: []string{"Release plan\nChanged: The rollout window was confirmed.\nNext: Verify the deployment."}})
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				if err := os.WriteFile(path, []byte(got+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			if want := strings.TrimSuffix(string(raw), "\n"); got != want {
				t.Fatalf("prompt differs from golden:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}
