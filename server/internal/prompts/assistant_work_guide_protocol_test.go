package prompts

import (
	"os"
	"testing"
)

// The persona-work reminder is pinned per language, and both forms a caller holds pick the same branch: the answer
// language name (compaction recovery) and the interface language code (segment hand-off). Regenerate with
// UPDATE_GOLDEN=1 and read the diff.
func TestWorkGuideProtocolGolden(t *testing.T) {
	for _, c := range []struct {
		golden string
		forms  []string
	}{
		{"zh-Hans", []string{"", "zh-Hans", "Chinese", "中文"}},
		{"en", []string{"English", "en", "fr"}},
		{"ja", []string{"日本語", "ja", "Japanese"}},
	} {
		path := "testdata/work_guide_protocol." + c.golden + ".golden"
		got := RenderWorkGuideProtocol(c.forms[0])
		if os.Getenv("UPDATE_GOLDEN") == "1" {
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, form := range c.forms {
			if got := RenderWorkGuideProtocol(form); got != string(want) {
				t.Errorf("language %q: persona-work reminder changed; rerun with UPDATE_GOLDEN=1 and read the diff:\n%s", form, got)
			}
		}
	}
}
