package prompts

import (
	"os"
	"strings"
	"testing"
)

// The segment translation prompt in each language the owner may read it in (docs/assistant/prompts.md "Language
// migration"): Chinese for no language, as the other translation prompts.
func TestTranslateSegmentsGoldens(t *testing.T) {
	for _, tc := range []struct{ language, golden string }{
		{language: "English", golden: "en"},
		{language: "", golden: "zh-Hans"},
		{language: "日本語", golden: "ja"},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			got := RenderTranslateSegments(Translation{Language: tc.language, Target: "Deutsch"})
			path := "testdata/translate_segments." + tc.golden + ".golden"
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
			for _, must := range []string{`<seg id="N">`, "⟦N⟧", "Deutsch"} {
				if !strings.Contains(got, must) {
					t.Fatalf("the prompt does not name %q", must)
				}
			}
		})
	}
}

// The blocks go one per line, their text as it is: the model reads what the reply says, nothing escaped.
func TestTranslateSegmentsInput(t *testing.T) {
	got := RenderTranslateSegmentsInput([]TranslateSegment{{"1", "Install"}, {"2", "Run ⟦1⟧ & <see> \"it\"\nnext line"}})
	want := "<seg id=\"1\">Install</seg>\n<seg id=\"2\">Run ⟦1⟧ & <see> \"it\"\nnext line</seg>\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
