package prompts

import (
	"strings"
	"testing"
)

func TestAgentTitlePromptsPreserveLanguageAndBracketPrefix(t *testing.T) {
	for name, sys := range map[string]string{
		"tab_name":     RenderTabName(),
		"session_name": RenderAgentSessionName(),
	} {
		for _, want := range []string{"<title_language>", "leading bracket prefix", "kebab-case or snake_case slug"} {
			if !strings.Contains(sys, want) {
				t.Errorf("%s system prompt missing %q:\n%s", name, want, sys)
			}
		}
		if strings.Contains(sys, "always English") || strings.Contains(sys, "lowercase English words joined by") {
			t.Errorf("%s system prompt still asks for English slugs:\n%s", name, sys)
		}
	}

	in := RenderTabNameInput(TabNameInput{
		Prompt:   "[体验测试] 复测：只读列出 ~/persona-test-hub 的文件",
		Language: "Chinese",
	})
	if !strings.Contains(in, "<task>\n[体验测试] 复测：只读列出 ~/persona-test-hub 的文件\n</task>") ||
		!strings.Contains(in, "<title_language>Chinese</title_language>") {
		t.Fatalf("RenderTabNameInput = %q", in)
	}
	noLang := RenderTabNameInput(TabNameInput{Prompt: "hello"})
	if strings.Contains(noLang, "<title_language>") {
		t.Fatalf("empty Language should omit <title_language>, got %q", noLang)
	}
}
