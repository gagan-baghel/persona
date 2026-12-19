package prompts

import (
	"path/filepath"
	"strings"
	"testing"
)

// The work guardrails are model instructions, so they are English single-source: every caller language renders the
// same English text, and no user-facing prose is produced here to localize.
func TestAssistantWriteDelegationIsEnglishSingleSource(t *testing.T) {
	const restriction = "In main chat, never edit work repositories directly"
	for _, locale := range []struct{ name, language string }{
		{"zh-Hans", ""},
		{"en", "English"},
		{"ja", "日本語"},
	} {
		t.Run(locale.name, func(t *testing.T) {
			for _, workGuide := range []bool{false, true} {
				data := AssistantClaudeMD{Language: locale.language, WorkGuide: workGuide}
				original := RenderAssistantClaudeMD(data)
				if strings.Contains(original, restriction) {
					t.Fatal("disabled settings changed the original delegation rule")
				}

				data.SOTAToolSurface = true
				got := RenderAssistantClaudeMD(data)
				_, content, found := strings.Cut(got, restriction)
				line, _, _ := strings.Cut(content, "\n")
				if !found {
					t.Fatalf("missing the main-chat write restriction with guide=%v", workGuide)
				}
				for _, want := range []string{"clone/fetch/checkout/switch/rebase/commit/push/reset", "Plan/Orchestrator", "`agent_send`", "`task_dispatch`", "Delegate even tiny changes"} {
					if !strings.Contains(line, want) {
						t.Errorf("with guide=%v, the write restriction is missing %q", workGuide, want)
					}
				}
				guardrails := render("assistant/work_guardrails", data)
				if !strings.Contains(got, guardrails) {
					t.Error("shared instructions omit work guardrails")
				}
				for _, want := range []string{"Pass `todo_id` to reuse an item if offered", "`task_plan`", "`every`", "`schedule_routine`"} {
					if !strings.Contains(guardrails, want) {
						t.Errorf("with guide=%v, compact guidance lacks %q", workGuide, want)
					}
				}
				for _, leftover := range []string{"主对话严禁", "メイン会話", "に委任する"} {
					if strings.Contains(guardrails, leftover) {
						t.Errorf("with guide=%v, the compact guidance kept the %q branch", workGuide, leftover)
					}
				}
				if !workGuide {
					assertGoldenFile(t, filepath.Join("testdata", "assistant_compact_tools."+locale.name+".golden"), guardrails)
				}
				if len(got) > len(original) {
					t.Errorf("with guide=%v, standing instructions grew by %d bytes", workGuide, len(got)-len(original))
				}
			}
		})
	}
}
