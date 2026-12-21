package truth

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/proto"
)

// AgentLive is the matter carrier test: an observed working session is live
// even when its current command looks repetitive or its progress timestamp
// has not advanced. Stalled-work and no-progress watches own that judgment;
// the unattended-matter sweep must not turn a live polling command into a
// missing carrier. A cleanly stopped session gets a short settling grace so
// turn completion and handoff can catch up.
func AgentLive(session proto.Session, now time.Time, settle time.Duration) bool {
	if runtime.SessionActive(session) {
		return true
	}
	return runtime.CleanlyStopped(session) && runtime.RecentlyActive(session, now, settle)
}

// ProgressLive reports whether the supervisor received a task progress report
// inside the task's active window. That report is independent of the node's
// session timestamps and is evidence that the work still has a next step.
func ProgressLive(reportedAt, now time.Time, ttl time.Duration) bool {
	return !reportedAt.IsZero() && ttl > 0 && now.Sub(reportedAt) < ttl
}
