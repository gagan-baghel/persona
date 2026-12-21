package fleetstate

import "github.com/nwverse/persona/server/internal/proto"

// AwaitingReply returns a non-nil slice of the idle rows that await a reply.
func AwaitingReply(list []proto.Session) []proto.Session {
	out := []proto.Session{}
	for i := range list {
		if list[i].AwaitsReply && list[i].State == proto.StateIdle {
			out = append(out, list[i])
		}
	}
	return out
}

// ClearStoppedAgentFromAssistant strips terminal stopped-agent read-only capabilities that an older node mistakenly
// applied to a non-default manager's offline assistant conversation.
func ClearStoppedAgentFromAssistant(row *proto.Session) {
	if row == nil || !row.Assistant || row.LogicalPlaceholder || row.PaneID != "" || row.SourceKind != "" {
		return
	}
	if row.Status != proto.StatusOffline && row.Status != proto.StatusInterrupted {
		return
	}
	c := row.Capabilities
	if c == nil || !c.Read || c.Send || !c.Terminal {
		return
	}
	caps := *c
	caps.Send = true
	caps.Interrupt = true
	caps.Approve = true
	caps.Terminal = false
	caps.StopCause = ""
	row.Capabilities = &caps
	row.ReadOnlyReason = ""
}
