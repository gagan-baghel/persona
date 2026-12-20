// Package idleclose decides when an idle or completed Agent session may receive a guarded stop.
// It keeps the timing and safety rules independent from the hub's session inventory and storage.
//
//persona:layer library
package idleclose

import (
	"time"

	todoruntime "github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// DefaultIdleCloseHours is idle_close_hours when unset; 0 turns the ordinary idle tier off.
	DefaultIdleCloseHours = 12
	MaxIdleCloseHours     = 24 * 365
	// IdleStalledFactor: an open task untouched for this many idle times no longer protects its agents.
	IdleStalledFactor = 3
	// DefaultDoneCloseMinutes is done_close_minutes when unset; 0 turns the completed tier off.
	DefaultDoneCloseMinutes = 30
	MaxDoneCloseMinutes     = 24 * 365 * 60
)

// Tier names the rule that made a session eligible. The completed tier has a shorter grace, but bypasses recent
// open-to-do updates only when there is no open to-do or every bound to-do is an intentional decision wait.
const (
	TierIdle = "idle"
	TierDone = "done"
)

// TaskProtection is what the root knows about the session's open to-do. UserCheck is personal acceptance and always
// protects the Agent; touched only protects the ordinary idle tier while the to-do is active. Its zero value has no
// open-to-do protection.
type TaskProtection struct {
	open         bool
	touched      time.Time
	userCheck    bool
	decisionWait bool
}

// NewTaskProtection builds the root's to-do facts for Closeable.
func NewTaskProtection(open bool, touched time.Time, userCheck bool) TaskProtection {
	return TaskProtection{open: open, touched: touched, userCheck: userCheck}
}

// WithDecisionWait says every open to-do bound to the session is an intentional decision wait. It is the only open-to-do
// state that permits the completed tier to bypass the ordinary recent-update protection.
func (t TaskProtection) WithDecisionWait(waiting bool) TaskProtection {
	t.decisionWait = waiting
	return t
}

// Decision is the policy result. Its state stays private to satisfy the library-layer record rules; the accessors
// expose exactly what the caller logs and branches on.
type Decision struct {
	close bool
	tier  string
	quiet time.Duration
}

// ShouldClose reports whether the selected tier permits a guarded stop.
func (d Decision) ShouldClose() bool { return d.close }

// Tier is TierIdle or TierDone when ShouldClose is true.
func (d Decision) Tier() string { return d.tier }

// Quiet is the time since the later of the observation start and the session's last activity.
func (d Decision) Quiet() time.Duration { return d.quiet }

// IdleAfter resolves idle_close_hours. An unset or invalid stored value keeps the default.
func IdleAfter(hours *int) time.Duration {
	h := DefaultIdleCloseHours
	if hours != nil && *hours >= 0 && *hours <= MaxIdleCloseHours {
		h = *hours
	}
	return time.Duration(h) * time.Hour
}

// Guarded archive limits and audit vocabulary shared by the manager's idle-archive HTTP layer.
const (
	MinArchiveMinutes     = 1
	MaxArchiveMinutes     = 365 * 24 * 60
	MaxArchiveReasonRunes = 200

	CodeCloseOffline = "close_offline"

	OutcomeArchivedNotRunning = "archived_not_running"
	OutcomeArchivedOnly       = "archived_only"
	OutcomeAlreadyArchived    = "already_archived"
)

// TerminalGraceMinutes resolves the optional terminal-reclaim quiet window. Unset or invalid
// values keep the historical 30-minute default; the valid range is one minute through one day.
func TerminalGraceMinutes(stored *int) int {
	if stored != nil && *stored >= 1 && *stored <= 1440 {
		return *stored
	}
	return 30
}

// DoneAfter resolves done_close_minutes. An unset or invalid stored value keeps the default.
func DoneAfter(minutes *int) time.Duration {
	m := DefaultDoneCloseMinutes
	if minutes != nil && *minutes >= 0 && *minutes <= MaxDoneCloseMinutes {
		m = *minutes
	}
	return time.Duration(m) * time.Minute
}

// ValidDoneMinutes reports whether the settings write accepts a completed-tier delay.
func ValidDoneMinutes(minutes int) bool {
	return minutes >= 0 && minutes <= MaxDoneCloseMinutes
}

// HasDoneEvidence reports the two terminal display states plus the runtime's explicit completed work phase. The status
// alone is only a herdr unread marker: a viewed terminal changes done to idle, while triage/failure may leave Work nil.
func HasDoneEvidence(c proto.Session) bool {
	return (c.Status == proto.StatusDone || c.Status == proto.StatusIdle) &&
		c.Work != nil && c.Work.Phase == proto.WorkDone
}

// TodoGateFact is the pure state the root collected for one open to-do linked to a session. Its fields stay private
// under the library record rule; NewTodoGateFact is the only constructor.
type TodoGateFact struct {
	updatedAt    time.Time
	decisionWait bool
	userCheck    bool
}

// NewTodoGateFact builds one open-to-do fact.
func NewTodoGateFact(updatedAt time.Time, decisionWait, userCheck bool) TodoGateFact {
	return TodoGateFact{updatedAt: updatedAt, decisionWait: decisionWait, userCheck: userCheck}
}

// EvaluateTodoGate aggregates every open to-do linked to a session. waiting is true only when at least one fact
// exists and all of them are decision waits, or when there is no open to-do. A missing active index row fails closed.
// touched is the newest update, so ordinary idle protection can consider a second, recently active to-do.
func EvaluateTodoGate(facts []TodoGateFact, missingActive bool) (open bool, touched time.Time, userCheck, waiting bool) {
	waiting = true
	for _, f := range facts {
		open = true
		if f.updatedAt.After(touched) {
			touched = f.updatedAt
		}
		userCheck = userCheck || f.userCheck
		waiting = waiting && f.decisionWait
	}
	if missingActive {
		open, waiting = true, false
	}
	return
}

// Closeable applies the work-state and to-do protections before the ordinary and completed timing rules.
// The caller still applies owner activity, App viewers, node refusals and the node's own final guard.
func Closeable(c proto.Session, since, now time.Time, idle, done time.Duration, task TaskProtection) Decision {
	if task.userCheck {
		return Decision{}
	}
	if c.Work != nil && (c.Work.Phase == proto.WorkBlocked || !c.Work.WakeAt.IsZero()) {
		return Decision{}
	}
	if done > 0 && HasDoneEvidence(c) && (!task.open || task.decisionWait) && RetirableAfter(c, since, now, done) {
		return Decision{close: true, tier: TierDone, quiet: Quiet(c, since, now)}
	}
	if idle <= 0 {
		return Decision{}
	}
	if task.open && now.Sub(task.touched) < idle*IdleStalledFactor {
		return Decision{}
	}
	if !RetirableAfter(c, since, now, idle) {
		return Decision{}
	}
	return Decision{close: true, tier: TierIdle, quiet: Quiet(c, since, now)}
}

// Busy reports work that must finish before a quiet period can run. The root uses it to restart its in-memory
// observation clock when a busy session becomes idle, so a long background task does not get closed immediately
// after it ends merely because its old first-sighting time has expired.
func Busy(c proto.Session) bool {
	if c.Work != nil && (c.Work.Phase == proto.WorkBlocked || !c.Work.WakeAt.IsZero()) {
		return true
	}
	switch {
	case c.Status == proto.StatusWorking || c.Status == proto.StatusBlocked || c.Status == proto.StatusUnknown:
		return true
	case c.State == proto.StateWorking || c.State == proto.StateNeedsYou || c.PendingInteractions > 0:
		return true
	}
	return HasUnfinishedWork(c)
}

// Quiet is how long the session has had no observed activity, counted from the later of since and UpdatedAt.
func Quiet(c proto.Session, since, now time.Time) time.Duration {
	last := since
	if c.UpdatedAt.After(last) {
		last = c.UpdatedAt
	}
	return now.Sub(last)
}

// RetirableAfter is the shared guarded-stop predicate for completed tasks, spawned agents and idle sweeps.
func RetirableAfter(s proto.Session, since, now time.Time, quiet time.Duration) bool {
	isRuntime := RuntimeCanClose(s)
	switch {
	case s.Assistant, s.Starting, !s.StartedByPersona, s.Archived:
		return false
	case !isRuntime && s.SourceKind != "":
		return false
	case s.Status == proto.StatusOffline || (!isRuntime && s.PaneID == ""):
		return false // not running: nothing to close
	case s.Status == proto.StatusWorking || s.Status == proto.StatusBlocked || s.Status == proto.StatusUnknown:
		return false // working, waiting, or the engine cannot tell
	case s.State == proto.StateWorking || s.State == proto.StateNeedsYou || s.PendingInteractions > 0:
		return false
	case HasUnfinishedWork(s):
		return false // more to come, or something it runs that the user may be using
	}
	// Only agents a node quits with Ctrl+C in their pane (node retire.go stoppable), or runtime-backed sessions with
	// an explicit close capability (session.retire close_terminal). agy quits in panes too (#11087).
	if !isRuntime && s.Agent != "" && s.Agent != "claude" && s.Agent != "codex" && s.Agent != "traex" && s.Agent != "agy" {
		return false
	}
	return Quiet(s, since, now) >= quiet
}

// HasUnfinishedWork protects queued input, loops, open ports and background agents, shells and workflows.
func HasUnfinishedWork(c proto.Session) bool {
	// An open port can still serve the user after the turn finishes. Keep that protection against automatic
	// retirement even for a daemon.
	if len(c.Queued) > 0 || c.Loop != nil || len(c.Ports) > 0 {
		return true
	}
	return todoruntime.BackgroundRunning(c)
}

// RuntimeCanClose reports whether c is a runtime-backed session with an explicit close capability.
func RuntimeCanClose(c proto.Session) bool {
	return c.SourceKind == proto.SourceRuntime &&
		!c.Assistant &&
		c.PaneID == "" &&
		c.Capabilities != nil &&
		!c.Capabilities.Terminal &&
		c.Capabilities.Close != nil && *c.Capabilities.Close
}
