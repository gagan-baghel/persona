package textfmt_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"testing"

	"github.com/nwverse/persona/server/internal/textfmt"
)

func TestToolDisplayNameShowsPersonaServer(t *testing.T) {
	for in, want := range map[string]string{
		"mcp__persona__mail_send":         "Persona · mail send",
		"mcp__plugin_persona__agent_read": "Persona · agent read",
		"mcp__persona":                    "Persona",
		"mcp__github__create_issue":       "github · create issue",
		"mcp__persona_extra__x":           "persona_extra · x",
		"Bash":                            "Bash",
		"":                                "",
	} {
		if got := textfmt.ToolDisplayName(in); got != want {
			t.Errorf("toolDisplayName(%q) = %q, want %q", in, got, want)
		}
	}
}
