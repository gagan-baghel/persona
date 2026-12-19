package fleetview_test

// A tool's title on a node's card (tool_title.go); the test lived in the assistant root before (#7891).

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/fleetview"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/i18n"
)

// A card for one of Persona's own MCP tools is titled with its name for people, in the user's language, whichever
// namespace the agent called it by (#4966): never the raw mcp__persona__… name. Other tools get none: the apps name
// those themselves.
func TestPersonaToolTitle(t *testing.T) {
	legacy := "mcp__" + compat.MCPServer + "__"
	for _, tc := range []struct {
		lang  i18n.Lang
		name  string
		input string
		want  string
	}{
		{i18n.ZhHans, "mcp__persona__report_to_supervisor", `{"kind":"done","text":"x"}`, "向督办汇报 · 完成"},
		{i18n.En, "mcp__persona__report_to_supervisor", `{"kind":"done","text":"x"}`, "Report to supervisor · Done"},
		{i18n.Ja, legacy + "report_to_supervisor", `{"kind":"blocked"}`, "監督役への報告 · 行き詰まり"},
		{i18n.En, "mcp__persona__report_to_supervisor", `{"kind":"question","urgent":false}`, "Report to supervisor · Question"},
		{i18n.En, "mcp__persona__report_to_supervisor", `{"kind":"progress","step":2}`, "Report to supervisor · Progress"},
		// A kind it does not know, or none: the tool alone.
		{i18n.En, "mcp__persona__report_to_supervisor", `{"kind":"family_phone"}`, "Report to supervisor"},
		{i18n.En, "mcp__persona__report_to_supervisor", `{"kind":"done.x"}`, "Report to supervisor"},
		{i18n.En, "mcp__persona__report_to_supervisor", `not json`, "Report to supervisor"},
		{i18n.ZhHans, "mcp__persona__todo_decision_add", `{}`, "记下一个决定"},
		{i18n.En, "mcp__plugin_persona__todo_decisions", `{}`, "The task's decisions"},
		{i18n.ZhHans, "mcp__persona__dispatch_start", `{}`, "交给另一台电脑"},
		{i18n.En, "mcp__persona__agent_start", `{}`, "New agent"},
		{i18n.En, "mcp__persona__agent_communication", `{"action":"send"}`, "Agent communication"},
		{i18n.ZhHans, "mcp__persona__agent_communication", `{"action":"send"}`, "Agent 代我沟通"},
		{i18n.Ja, legacy + "agent_communication", `{"action":"send"}`, "エージェントによる代理連絡"},
		// The phone's and mail tools as the chat's rows name them; any other of Persona's by its words.
		{i18n.En, "mcp__persona__phone_contacts_search", `{}`, "iPhone · contacts search"},
		{i18n.ZhHans, "mcp__persona__mail_send", `{}`, "邮件 · send"},
		{i18n.En, "mcp__persona__agent_read", `{}`, "Persona · agent read"},
		// Not one of Persona's tools.
		{i18n.En, "Bash", `{}`, ""},
		{i18n.En, "mcp__github__create_issue", `{}`, ""},
		{i18n.En, "mcp__persona", `{}`, ""},
		{i18n.En, "mcp__persona__", `{}`, ""},
		{i18n.En, "report_to_supervisor", `{"kind":"done"}`, ""},
	} {
		if got := fleetview.PersonaToolTitle(tc.lang, tc.name, json.RawMessage(tc.input)); got != tc.want {
			t.Errorf("%s %s %s: %q, want %q", tc.lang, tc.name, tc.input, got, tc.want)
		}
	}
	// Every tool an Agent calls without a card, the dispatch tools that still ask, and every kind of report has its
	// own name in each language.
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		for _, tool := range append(append([]string{}, assistantwire.AgentOwnTools...), "dispatch_start", "dispatch_read") {
			if fleetview.ToolTitle(l, tool) == "" {
				t.Errorf("%s: %s has no name for people", l, tool)
			}
		}
		for _, kind := range []string{"progress", "question", "blocked", "done"} {
			if got := fleetview.PersonaToolTitle(l, "mcp__persona__report_to_supervisor", json.RawMessage(`{"kind":"`+kind+`"}`)); got == fleetview.ToolTitle(l, "report_to_supervisor") {
				t.Errorf("%s: a %s report has no kind in its title: %q", l, kind, got)
			}
		}
	}
}
