package fleetview

import (
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/i18n"
)

// PersonaToolTitle is one of Persona's own MCP tools, called by its full name (mcp__persona__…, the compatibility
// namespace too), by its name for people in l for the title of a node's card (#4966): the catalog's name
// (assistant-tool_titles), a report to the supervisor with what it reports ("Report to supervisor · Done"), the
// phone's and mail tools by their family and the rest of the name as the chat's tool rows say them ("iPhone · contacts
// search"), any other "Persona · agent read". "" for every other tool: the apps name those themselves. Without input,
// the tool alone ("Report to supervisor"; Interaction.ToolNameTitle).
func PersonaToolTitle(l i18n.Lang, name string, input json.RawMessage) string {
	name = compat.CanonicalMCPToolName(name)
	rest, ok := strings.CutPrefix(name, "mcp__")
	i := strings.LastIndex(rest, "__")
	if !ok || i <= 0 || !compat.IsMCPServer(strings.TrimPrefix(rest[:i], "plugin_")) || rest[i+2:] == "" {
		return ""
	}
	tool := rest[i+2:]
	if tool == "report_to_supervisor" {
		var a struct {
			Kind string `json:"kind"`
		}
		_ = json.Unmarshal(input, &a)
		key := "assistant-tool_titles.report_to_supervisor_" + a.Kind
		if a.Kind != "" && !strings.ContainsAny(a.Kind, ". ") && i18n.Has(key) {
			return i18n.T(l, "assistant-tool_titles.report_to_supervisor") + " · " + i18n.T(l, key)
		}
	}
	if t := ToolTitle(l, tool); t != "" {
		return t
	}
	words := func(s string) string { return strings.ReplaceAll(s, "_", " ") }
	for _, family := range []string{"phone", "mail"} {
		if what, ok := strings.CutPrefix(tool, family+"_"); ok && what != "" {
			return i18n.T(l, "assistant-tool_titles.family_"+family) + " · " + words(what)
		}
	}
	return "Persona · " + words(tool)
}

// ToolTitle is one of the manager's own tools by its name for people ("iPhone control"), "" for any other.
func ToolTitle(l i18n.Lang, tool string) string {
	key := "assistant-tool_titles." + strings.ReplaceAll(tool, ".", "_")
	if tool == "" || !i18n.Has(key) {
		return ""
	}
	return i18n.T(l, key)
}
