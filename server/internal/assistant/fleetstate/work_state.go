package fleetstate

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// WorkState is the unified state once the work state is known: a turn that is
// done, or blocked on something the manager waits out for it, no longer counts as
// "Unread" (docs/assistant/agent-work.md "Model"). A wait nobody will end (the
// wakes off, or dropped because the user went near it) stays "Unread".
func WorkState(state string, w *proto.WorkState) string {
	if state != proto.StateUnread || w == nil {
		return state
	}
	if w.Phase == proto.WorkDone || ManagerWaits(w) {
		return proto.StateIdle
	}
	return state
}

// ManagerWaits reports whether w is a wait that ends without the user — the
// manager wakes it (wake_at), or it wakes itself (a background task, a /loop: on
// external with nothing named to wait for).
func ManagerWaits(w *proto.WorkState) bool {
	if w.Phase != proto.WorkBlocked || w.On == proto.WaitUser {
		return false
	}
	return !w.WakeAt.IsZero() || w.On == proto.WaitExternal && w.Wait == "" && w.Agent == nil
}

// EndedAt is when a stopped turn ended: the Work turn time when known, else the
// session update time.
func EndedAt(sess proto.Session) time.Time {
	if sess.Work != nil && !sess.Work.TurnAt.IsZero() {
		return sess.Work.TurnAt
	}
	return sess.UpdatedAt
}

// FinishedDue is the soonest deadline at which a Just-finished row leaves its
// window; zero when none qualifies.
func FinishedDue(list []proto.Session, window time.Duration) time.Time {
	var due time.Time
	for _, sess := range list {
		if sess.Work == nil || !sess.Work.JustFinished {
			continue
		}
		if at := EndedAt(sess).Add(window); due.IsZero() || at.Before(due) {
			due = at
		}
	}
	return due
}
