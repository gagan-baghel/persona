package inboxrun

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// AutomationEntry builds the catalog description for one Inbox automation setting key.
// The owner binds the supported actions at the call site.
func AutomationEntry(key string, actions []string) assistantwire.Setting {
	switch key {
	case AuditKey:
		return assistantwire.Setting{
			Key:     key,
			Actions: actions,
			Title:   "Inbox automation run audit",
			About:   "The newest command-source and script executions (bounded ring). Read-only.",
			Value:   `{"entries":[]}`,
		}
	default:
		return assistantwire.Setting{
			Key:     key,
			Actions: actions,
			Title:   "Inbox command sources and run-script rules",
			About: "Off by default. Registers scheduled read-only commands whose output records become Inbox items " +
				"without the triage model, and scripts that run when a rule matches an item. Only absolute paths the " +
				"owner registered are executed, with timeouts, output caps and an audit ring; every write requires phone confirmation.",
			Value: `{"enabled":false,"sources":[],"scripts":[],"rules":[]}`,
		}
	}
}
