package nodekit

import (
	"os"
	"path/filepath"
	"strings"
)

// CompactParams builds the session.send parameters for a standalone compaction.
func CompactParams(sessionID, command, cwd string, localAgy, silent bool) map[string]any {
	params := map[string]any{"session_id": sessionID, "text": command}
	if silent {
		params["silent_compaction"] = true
	}
	// agy treats trailing text as a question. Use the summary-only command when the
	// workspace already supplies the instructions, otherwise mark them as maintenance.
	if instructions, ok := strings.CutPrefix(command, "/compact "); localAgy && ok && instructions != "" {
		params["compact_only"] = true
		if rules, err := os.ReadFile(filepath.Join(cwd, "AGENTS.md")); err == nil && strings.Contains(string(rules), instructions) {
			params["text"] = "/compact"
		}
	}
	return params
}
