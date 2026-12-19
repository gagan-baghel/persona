package cardpolicy

import (
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// CardSessionMissing reports whether a relay error deterministically proves the card's
// reviewer session no longer exists (session_not_found / conversation gone). The caller
// first excludes in-doubt sends (the message may have landed); this pure classifier only
// reads the code and message text.
func CardSessionMissing(code string, coded bool, errMsg string) bool {
	if coded {
		switch code {
		case "session_not_found", "not_found", "session_gone", "conversation_deleted",
			proto.NotFoundSessionUnreadable, proto.NotFoundUnknownSession:
			return true
		}
	}
	low := strings.ToLower(errMsg)
	return strings.Contains(low, "session_not_found") ||
		strings.Contains(low, "session_gone") ||
		strings.Contains(low, "conversation_deleted")
}
