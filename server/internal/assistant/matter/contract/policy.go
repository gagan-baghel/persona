package contract

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
)

// AfterAcceptance preserves the state of an ongoing matter. A refused last
// step would leave a violation, even if an earlier check found it healthy.
func (s InvariantState) AfterAcceptance(c Continuation) InvariantState {
	if s.invariantState == 0 || c.continuation == 0 {
		defect.Raise("contract.AfterAcceptance", "unknown state or continuation")
	}
	switch {
	case s == InvariantStateClosed(), c == ContinuationSingle():
		return InvariantStateClosed()
	case c == ContinuationActive():
		return InvariantStateOk()
	case s == InvariantStateEscalated():
		return s
	default:
		return InvariantStateViolation()
	}
}

// CanAccept reports whether the remaining work is covered after this step.
func (s InvariantState) CanAccept(c Continuation) bool {
	next := s.AfterAcceptance(c)
	return next == InvariantStateClosed() || next == InvariantStateOk()
}

// CanClose requires an explicit report and a disposition for every finding.
func (f Findings) CanClose() bool {
	if f.findings == 0 {
		defect.Raise("contract.Findings.CanClose", "unknown report")
	}
	return f == FindingsOrdinary() || f == FindingsClean() || f == FindingsResolved()
}

// Allows checks a single wait. Only a date evidenced by the owner can extend it.
func (w Wait) Allows(now, until instant.Instant) bool {
	if w.wait == 0 {
		defect.Raise("contract.Wait.Allows", "unknown wait")
	}
	return now.Known() && until.Known() && now.Before(until) &&
		(w == WaitOwnerDate() || !now.After(instant.ParseMinutes(14*24*60)).Before(until))
}
