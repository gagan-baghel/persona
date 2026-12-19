package node

import (
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/sessionorigin"
)

// settingsAssistToolDenied is the node-side backstop for the manager's narrow settings tool surface. The launch flags
// omit every built-in; a resumed or already-running process is still refused here before Bash/Read/Write/Edit or any
// non-Persona MCP tool can execute. Persona calls reach the manager, which applies its own allowlist and session rules.
func (n *Node) settingsAssistToolDenied(session, tool string) bool {
	if session == "" || !sessionorigin.IsSettingsAssistOrigin(n.assistantOrigin(session)) {
		return false
	}
	_, persona := compat.PersonaMCPTool(tool)
	return !persona
}
