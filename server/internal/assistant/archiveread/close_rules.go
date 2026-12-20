package archiveread

import (
	"errors"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// CloseBusy reports whether closing the agent now would cut off work, or something it runs the user may be using: the
// archive-busy rule plus a blocked/needs-you state, a /loop, queued messages or a server it runs. Closing would stop
// what the user may be using.
func CloseBusy(s proto.Session) bool {
	return ArchiveBusy(s) || s.Status == proto.StatusBlocked || s.State == proto.StateNeedsYou || s.Loop != nil || len(s.Queued) > 0 || len(s.Ports) > 0
}

// IsUnknownNodeMethod reports whether err is a node's "unknown method" refusal for method (or any method when method is
// empty): an old node that does not know session.retire / session.retire_guarded / session.close.
func IsUnknownNodeMethod(err error, method string) bool {
	if err == nil {
		return false
	}
	var re *rpc.Error
	if errors.As(err, &re) {
		msg := strings.ToLower(re.Message)
		if re.Code == "unknown_method" || re.Code == "method_not_found" || strings.Contains(msg, "unknown method") || strings.Contains(msg, "method_not_found") {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unknown method") && (method == "" || strings.Contains(err.Error(), method))
}

// RetireRefusalKey says in the user's words why a node would not close an agent (node retire.go's refusals), mapped to
// the i18n key the archive-and-close answer carries.
func RetireRefusalKey(why string) string {
	switch {
	case strings.HasPrefix(why, "the agent is"), strings.HasPrefix(why, "still starting"):
		return "hub-agent_archives.close_busy"
	case strings.Contains(why, "another tool"), strings.Contains(why, "engine"), strings.HasPrefix(why, "Orca"):
		return "hub-agent_archives.close_engine"
	case strings.Contains(why, "transcript"), strings.Contains(why, "launcher"), strings.HasPrefix(why, "cannot resume"):
		return "hub-agent_archives.close_not_resumable"
	}
	return "hub-agent_archives.close_refused"
}

// ConfirmationArchiveSafe reports whether a blocked confirmation row is safe to force-cancel: it is a non-assistant
// blocked session whose blocked card is treated as cancelled for the busy check. The row is copied by value and the
// transient status/state/pending counts are reset only on that copy.
func ConfirmationArchiveSafe(row proto.Session) bool {
	if row.Assistant || row.Status != proto.StatusBlocked {
		return false
	}
	row.Status = proto.StatusIdle
	if row.State == proto.StateNeedsYou {
		row.State = proto.StateIdle
	}
	row.PendingInteractions = 0
	return !CloseBusy(row)
}
