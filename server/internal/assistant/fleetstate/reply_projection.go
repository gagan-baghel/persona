package fleetstate

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// AwaitingReplyRows are the rows of list the reply reminders can pick (the
// first check of root replyWaits), copied: only those are read of the list
// told last, and the whole decorated list is several KB a session. Never nil,
// even when none qualifies: a machine told once is not decorated again for the
// reminders (shownList).
func AwaitingReplyRows(list []proto.Session) []proto.Session {
	out := []proto.Session{}
	for i := range list {
		if list[i].AwaitsReply && list[i].State == proto.StateIdle {
			out = append(out, list[i])
		}
	}
	return out
}

// MayAsk reports whether a node's session may be awaiting a reply once
// decorated (stopped, and asking or not read by the node). With the triage on,
// any stopped one may be waiting on the user by its verdict.
func MayAsk(sess *proto.Session, triage bool) bool {
	if sess.Status != proto.StatusDone && sess.Status != proto.StatusIdle {
		return false
	}
	return triage || sess.Asks != "" || !sess.AsksRead && sess.LastText != ""
}

// ReplyRelatedKey names the question a reply reminder waits on: the session and
// the moment its turn stopped on it, so reminders of one question merge while a
// new question of the same agent rings again.
func ReplyRelatedKey(sess proto.Session) string {
	return "reply:" + sess.SessionID + "@" + sess.UpdatedAt.UTC().Format(time.RFC3339Nano)
}
