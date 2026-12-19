package views

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/sessionauth"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// pageRoutineRefusedTool names the tools a page-bound routine run is never listed (PageToolListedChecked).
func pageRoutineRefusedTool(name string) bool {
	switch name {
	case "notify_user", "inbox_post", "phone_notify", assistantwire.ArtifactToolName:
		return true
	}
	return false
}

// routineTools preserves order and always returns a non-nil list. With no
// verified grant, keep only tools common to both possible caller identities.
func routineTools(tools []proto.Tool, pageID string, allowed bool) []proto.Tool {
	out := make([]proto.Tool, 0, len(tools))
	for _, tool := range tools {
		if pageRoutineRefusedTool(tool.Name) {
			continue
		}
		if tool.Name == PageToolName {
			if !allowed {
				continue
			}
			tool = pageRoutineTool(pageID)
		}
		out = append(out, tool)
	}
	return out
}

// pageRoutineAttested reports whether the node attested that the caller is a routine's run.
func pageRoutineAttested(ctx context.Context) bool {
	attested := sessionauth.PageRoutineAttestationOf(ctx)
	return attested.Known() && attested.Routine() != ""
}

// PageRoutineIdentityFailure fails an attested routine explicitly. Other sessions receive a non-cacheable ordinary-agent
// tool list without the page-routine-dependent tools: no page access and no revision while their identity is unavailable.
func PageRoutineIdentityFailure(ctx context.Context, err error, tools []proto.Tool, language string) map[string]any {
	if pageRoutineAttested(ctx) {
		return map[string]any{"error": err.Error()}
	}
	return map[string]any{"tools": routineTools(tools, "", false), "tool_language": language}
}
