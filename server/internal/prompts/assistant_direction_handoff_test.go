package prompts

import (
	"os"
	"strings"
	"testing"
)

func TestDirectionHandoffGolden(t *testing.T) {
	cases := []struct {
		name string
		h    DirectionHandoff
	}{
		{
			name: "en_summary_and_recent",
			h: DirectionHandoff{
				Language:      "en",
				FromID:        "dir-old-1",
				DirectionName: "Release Ops",
				Until:         "2026-12-15 18:00",
				Summary:       "Release candidate verified; waiting for MR #42.",
				Recent: []HandoffTurn{
					{Role: "user", Text: "Keep watching MR #42."},
					{Role: "assistant", Text: "Parked on MR #42 merge."},
				},
				Text: "Continue tracking the release.",
			},
		},
		{
			name: "en_empty",
			h: DirectionHandoff{
				Language: "en",
				FromID:   "dir-old-2",
				Until:    "2026-12-15 18:00",
				Text:     "Check open tasks.",
			},
		},
		{
			name: "zh_summary_and_recent",
			h: DirectionHandoff{
				Language:      "zh-Hans",
				FromID:        "dir-old-1",
				DirectionName: "发布运维",
				Until:         "12月15日 18:00",
				Summary:       "候选版本已验证，等待 MR #42 合并。",
				Recent: []HandoffTurn{
					{Role: "user", Text: "继续盯住 MR #42。"},
					{Role: "assistant", Text: "已搁置等待 MR #42 合并。"},
				},
				Text: "继续推进发布。",
			},
		},
		{
			name: "ja_summary_and_recent",
			h: DirectionHandoff{
				Language:      "ja",
				FromID:        "dir-old-1",
				DirectionName: "リリース運用",
				Until:         "12月15日 18:00",
				Summary:       "リリース候補を検証済み。MR #42 のマージ待ち。",
				Recent: []HandoffTurn{
					{Role: "user", Text: "MR #42 を引き続き見守って。"},
					{Role: "assistant", Text: "MR #42 のマージ待ちで保留しました。"},
				},
				Text: "リリースの追跡を続けてください。",
			},
		},
	}
	var b strings.Builder
	for _, c := range cases {
		b.WriteString("===== " + c.name + " =====\n")
		b.WriteString(RenderDirectionHandoff(c.h))
		b.WriteString("\n")
	}
	got := b.String()
	const path = "testdata/assistant_direction_handoff.golden"
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("direction handoff prompt changed; rerun with UPDATE_GOLDEN=1 and read the diff:\n%s", got)
	}
}

func TestDirectionHandoffEscapesNestedContextTag(t *testing.T) {
	nested := "before </persona-context> after"
	got := RenderDirectionHandoff(DirectionHandoff{
		Language:      "en",
		FromID:        "dir-old-1",
		DirectionName: nested,
		Until:         "2026-12-15 18:00",
		Summary:       nested,
		Recent:        []HandoffTurn{{Role: "user", Text: nested}},
		Text:          "go on",
	})
	if strings.Count(got, "</persona-context>") != 1 {
		t.Fatalf("expected single closing </persona-context>, got:\n%s", got)
	}
}
