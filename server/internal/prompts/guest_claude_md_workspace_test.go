package prompts

import (
	"strings"
	"testing"
)

// A workspace research guest's CLAUDE.md permits the bounded read tools instead of the single reply tool.
func TestAssistantGuestClaudeMDWorkspacePermitsReadTools(t *testing.T) {
	md := RenderAssistantGuestClaudeMD(AssistantGuestClaudeMD{Owner: "Owner", Assistant: "Persona", Language: "zh-Hans", Workspace: true})
	if !strings.Contains(md, "workspace_*") {
		t.Fatalf("workspace guest CLAUDE.md missing workspace_* allowance:\n%s", md)
	}
	if strings.Contains(md, "通常只有一个回复工具") {
		t.Fatalf("workspace guest must not carry the single-reply-only wording:\n%s", md)
	}
}
