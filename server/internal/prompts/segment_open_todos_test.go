package prompts

import (
	"os"
	"strings"
	"testing"
)

// The open to-do pointers' header and omission line a segment handoff carries, in each language the owner may read
// (docs/assistant/prompts.md "Language migration"); anything else is English, as before.
func TestSegmentOpenTodosGoldens(t *testing.T) {
	for _, language := range []string{"en", "zh-Hans", "ja"} {
		t.Run(language, func(t *testing.T) {
			got := RenderSegmentOpenTodosHeader(language) + "\n" + RenderSegmentOpenTodosOmitted(language, 3)
			path := "testdata/segment_open_todos." + language + ".golden"
			if os.Getenv("PROMPTS_UPDATE") != "" {
				if err := os.WriteFile(path, []byte(got+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if want := strings.TrimSuffix(string(raw), "\n"); got != want {
				t.Fatalf("prompt differs from golden:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}
