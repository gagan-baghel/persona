package prompts

import (
	"strings"
	"testing"
)

func TestRenderLeaderKBMemory(t *testing.T) {
	if got := RenderLeaderKBMemory(LeaderProjectMemory{Language: "English", Project: "Persona"}); got != "" {
		t.Fatalf("empty entries must return empty string, got %q", got)
	}
	for _, tc := range []struct {
		lang string
		want string
	}{
		{"", "本方向项目的决策、踩坑与经验（Persona）"},
		{"English", "Direction project decisions, pitfalls & lessons (Persona):"},
		{"日本語", "この方向のプロジェクト記録・教訓（Persona）"},
	} {
		got := RenderLeaderKBMemory(LeaderProjectMemory{
			Language: tc.lang,
			Project:  "Persona",
			Entries:  []MemoryEntry{{Text: "[decision|accepted] Use strict mode"}},
		})
		if !strings.Contains(got, tc.want) || !strings.Contains(got, "[decision|accepted] Use strict mode") {
			t.Fatalf("lang=%q got=%q want=%q", tc.lang, got, tc.want)
		}
	}
}
