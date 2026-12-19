package turnresume

import "github.com/nwverse/persona/server/internal/proto"

// SessionEngineAgent reports the runtime engine a session row runs on.
func SessionEngineAgent(row proto.Session) string {
	if row.Agent == "" && row.SourceKind != proto.SourceRuntime {
		return "claude"
	}
	return row.Agent
}
