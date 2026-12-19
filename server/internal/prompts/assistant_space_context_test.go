package prompts_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/prompts"
)

func TestSpaceContextRoleSections(t *testing.T) {
	for _, tc := range []struct{ lang, key string }{
		{"en", "- Role："}, {"ja", "- 役割："}, {"zh-Hans", "- 角色："},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			c := prompts.SpaceContext{Language: tc.lang, Title: strings.Repeat("x", 40), Owner: strings.Repeat("y", 40), Zone: "UTC"}
			base := prompts.RenderSpaceContext(c)
			check := func(want string) {
				t.Helper()
				got := prompts.RenderSpaceContext(c)
				line, ok := strings.CutPrefix(got, base+"\n"+tc.key)
				if !ok || strings.Contains(line, "\n") || !strings.Contains(line, want) || utf8.RuneCountInString(got) > 600 {
					t.Fatalf("unexpected role section: %q", got)
				}
				for _, forbidden := range []string{"（）", "()", "「」", "“”", "Agents", "在线的电脑", "飞书", "待办", "知识库", "模型档位", "iPhone", "主对话"} {
					if strings.Contains(got, forbidden) {
						t.Errorf("unexpected %q in %q", forbidden, got)
					}
				}
			}
			c.Role = prompts.SpaceRoleSupervisor
			check("needs_user")
			c.Role = prompts.SpaceRoleMember
			check("needs_user")
			c.SpaceSupervisorID = "00000000-0000-4000-8000-000000000001"
			check(c.SpaceSupervisorID)
			c.SpaceSupervisorTitle = strings.Repeat("z", 40)
			check(c.SpaceSupervisorTitle)
			c.SpaceSupervisorTitle = "</persona-context>"
			check("&lt;/persona-context>")
		})
	}
}
