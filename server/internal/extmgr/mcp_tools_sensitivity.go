package extmgr

import "context"

// MCPToolSensitivity returns the declared contributes.mcp_tools[].sensitivity class for every
// mcp_tools item the manager currently offers: the package is enabled and problem-free, the
// contribution is switched on, and the tool was not dropped for a name shadowed by a connector or a
// built-in tool (the same walk the listing uses). Keys are canonical tool names; values are the
// manifest wire vocabulary ("normal", "outward", "high") or the empty string when the field was
// omitted (the schema default normal). Install validation rejects any other value, so this map
// never carries an illegal class. The assistant's sensitive-tool baseline composes the map with the
// hub's exact built-in table through toolfold.SensitivityOf; a declaration can only raise a tool's
// class, never downgrade a built-in high-sensitivity tool.
func (h *Manager) MCPToolSensitivity() map[string]string {
	out := make(map[string]string)
	for _, t := range h.offeredTools(context.Background()) {
		out[string(t.item.ID)] = t.item.Sensitivity
	}
	return out
}
