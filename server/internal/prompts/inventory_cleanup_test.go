package prompts

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestInventoryCleanupPromptUsesStartForApproval(t *testing.T) {
	for _, tc := range []struct {
		locale string
		lang   string
		want   []string
	}{
		{"zh-Hans", "", []string{"只读盘点", "清单、范围和后果", "一张「开始」卡", "澄清", "重新确认"}},
		{"en", "English", []string{"read-only inventory", "targets, scope, and effects", "one Start card", "clarify unknowns", "fresh Start"}},
		{"ja", "日本語", []string{"読み取り専用の調査", "対象・範囲・影響", "「開始」カードで一度", "不明点の確認", "再確認"}},
	} {
		for _, profile := range []AssistantClaudeMD{
			{VisualAnswersDensity: "auto"},
			{VisualAnswersDensity: "text_only"},
			{WorkGuide: true, SOTAToolSurface: true, ModelLed: true, Autonomous: true},
		} {
			profile.Language = tc.lang
			got := RenderAssistantClaudeMD(profile)
			lines := strings.Split(got, "\n")
			i := slices.IndexFunc(lines, func(line string) bool {
				return strings.Contains(line, "owner_step") && strings.Contains(line, "irreversible") &&
					strings.Contains(line, "`task_plan`") && strings.Contains(line, "`ask_user`")
			})
			if i < 0 {
				t.Errorf("%s density=%q autonomous=%v: no inventory handoff guidance", tc.locale, profile.VisualAnswersDensity, profile.Autonomous)
				continue
			}
			for _, want := range tc.want {
				if !strings.Contains(lines[i], want) {
					t.Errorf("%s density=%q autonomous=%v: approval guidance missing %q", tc.locale, profile.VisualAnswersDensity, profile.Autonomous, want)
				}
			}
			assertInventoryCleanupGolden(t, "planner."+tc.locale, lines[i])
		}
		assertInventoryCleanupGolden(t, "worker."+tc.locale, RenderIrreversibleTaskConstraint(tc.lang))
	}
}

func assertInventoryCleanupGolden(t *testing.T, name, got string) {
	t.Helper()
	path := "testdata/inventory_cleanup." + name + ".golden"
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(got+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got+"\n" != string(want) {
		t.Fatalf("%s changed: %q", path, got)
	}
}
