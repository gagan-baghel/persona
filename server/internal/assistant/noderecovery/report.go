// Package noderecovery holds what the node recovery sweep (assistant/node_recovery.go, #14781) tells the supervisor
// about one task once its computer is back (#30254). A wake whose delivery is in doubt is reported as queued, never as
// failed or sent again; when every Agent the sweep could not resume is one the computer's reboot cut off, the report
// says they can be resumed instead of calling them closed. It takes plain inputs: the assistant root package gathers
// the tasks and sessions, and sends the wakes and the signals.
//
//persona:layer library
package noderecovery

import (
	"fmt"

	"github.com/nwverse/persona/server/internal/proto"
)

// Report is one task's account of a sweep, kept as the sweep goes through the task's Agents.
type Report struct {
	queued  []string
	cut     bool // every Agent the sweep could not resume is one the reboot cut off
	missing bool // one of those is not listed again yet
}

// NewReport starts a task's report; rebooted says whether the computer came back from a reboot.
func NewReport(rebooted bool) *Report { return &Report{cut: rebooted} }

// Queued notes a wake the node may have taken but did not confirm (send_now_in_doubt: Claude Code shows it queued
// behind its current turn). It is not a failure, and a second wake would run twice.
func (r *Report) Queued(step string) {
	r.queued = append(r.queued, fmt.Sprintf("%s (wake queued behind the current turn; delivery not confirmed — do not send it again)", step))
}

// QueuedNotes are the notes of the wakes Queued, in order.
func (r *Report) QueuedNotes() []string { return r.queued }

// Unresumable notes an Agent the sweep could not resume: cutOff when the reboot cut it off (CutOff; a failed wake never
// is), listed when its computer lists it again.
func (r *Report) Unresumable(cutOff, listed bool) {
	if !cutOff {
		r.cut = false
	} else if !listed {
		r.missing = true
	}
}

// Detail is detail with the reboot's sentence when every Agent the sweep could not resume was cut off by the reboot,
// and whether that is so: those are not "closed, no wake", since a restart's stop lets the supervisor resume them.
func (r *Report) Detail(detail string) (string, bool) {
	if !r.cut {
		return detail, false
	}
	detail += "; these Agents were interrupted by the reboot, not closed by the user or for being idle; " +
		"they can be resumed with agent_send resume: true"
	if r.missing {
		detail += " (a missing one only once its computer lists it again)"
	}
	return detail, true
}

// CutOff reports whether an Agent is one the computer's reboot cut off: after a reboot, listed as interrupted
// (node/interrupted.go) and not stopped by the user, so the supervisor may resume it (proto.StopCause.
// SupervisorMayResume), or not listed again yet.
func CutOff(rebooted, listed bool, s proto.Session) bool {
	if !rebooted {
		return false
	}
	if !listed {
		return true
	}
	cause := proto.StopUnknown
	if s.Capabilities != nil {
		cause = s.Capabilities.StopCause
	}
	return s.Status == proto.StatusInterrupted && cause.SupervisorMayResume()
}
