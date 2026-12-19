package prompts

import (
	"strings"
	"testing"
)

// The write boundary is model instruction text too: every caller language renders the same English rule.
func TestAssistantWriteBoundaryDelegationIsEnglishSingleSource(t *testing.T) {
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

				data.WriteBoundary = true
				got := RenderAssistantClaudeMD(data)
				_, content, found := strings.Cut(got, restriction)
				line, _, _ := strings.Cut(content, "\n")
				if !found {
					t.Fatalf("missing the main-chat write restriction with guide=%v", workGuide)
				}
				for _, want := range []string{"clone/fetch/checkout/switch/rebase/commit/push/reset", "Plan/Orchestrator", "`agent_send`", "`task_plan`", "Delegate even tiny changes"} {
					if !strings.Contains(line, want) {
						t.Errorf("with guide=%v, the write restriction is missing %q", workGuide, want)
					}
				}
				for _, leftover := range []string{"主对话严禁", "メイン会話", "に委任する"} {
					if strings.Contains(render("assistant/work_guardrails", data), leftover) {
						t.Errorf("with guide=%v, the write restriction kept the %q branch", workGuide, leftover)
					}
				}
				if len(got) > len(original) {
					t.Errorf("with guide=%v, standing instructions grew by %d bytes", workGuide, len(got)-len(original))
				}

				data.SOTAToolSurface = true
				combined := RenderAssistantClaudeMD(data)
				data.WriteBoundary = false
				if combined != RenderAssistantClaudeMD(data) {
					t.Errorf("with guide=%v, write boundary changed the compact tool guidance", workGuide)
				}
			}
		})
	}
}
