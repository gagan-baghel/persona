package meetingsession

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// StopStatus is the session-row status that means a turn stopped.
//
// The zero StopStatus is no status; only the constructors make one.
type StopStatus struct{ stopStatus uint8 }

const (
	stopDone        uint8 = 1
	stopIdle        uint8 = 2
	stopInterrupted uint8 = 3
	stopOffline     uint8 = 4
	stopOther       uint8 = 5
)

// StopStatusDone is the finished status.
func StopStatusDone() StopStatus { return StopStatus{stopStatus: stopDone} }

// StopStatusIdle is the idle status.
func StopStatusIdle() StopStatus { return StopStatus{stopStatus: stopIdle} }

// StopStatusInterrupted is the interrupted status.
func StopStatusInterrupted() StopStatus { return StopStatus{stopStatus: stopInterrupted} }

// StopStatusOffline is the offline status.
func StopStatusOffline() StopStatus { return StopStatus{stopStatus: stopOffline} }

// StopStatusOther is any status that is not a stop.
func StopStatusOther() StopStatus { return StopStatus{stopStatus: stopOther} }

// Accepted reports the row status counts as a stop the hub can end a mark on.
func (s StopStatus) Accepted() bool {
	return s.stopStatus == stopDone || s.stopStatus == stopIdle ||
		s.stopStatus == stopInterrupted || s.stopStatus == stopOffline
}

// known raises a defect on the zero status.
func (s StopStatus) known(op string) {
	if s.stopStatus == 0 {
		defect.Raise(op, "the zero StopStatus")
	}
}

// RestartState says whether the stop was observed after a restart, which ends a mark regardless of the row time.
//
// The zero RestartState is no observation; only the constructors make one.
type RestartState struct{ restartState uint8 }

const (
	restartLive      uint8 = 1
	restartRestarted uint8 = 2
)

// RestartStateLive is a row observed without a restart gap.
func RestartStateLive() RestartState { return RestartState{restartState: restartLive} }

// RestartStateRestarted is a row from after the hub restarted and lost the end event.
func RestartStateRestarted() RestartState { return RestartState{restartState: restartRestarted} }

// IsRestarted reports the stop came after a restart.
func (r RestartState) IsRestarted() bool { return r.restartState == restartRestarted }

// known raises a defect on the zero observation.
func (r RestartState) known(op string) {
	if r.restartState == 0 {
		defect.Raise(op, "the zero RestartState")
	}
}

// StartKind says whether a seen start is the same turn reconnecting or a new turn after a stop.
//
// The zero StartKind is no observation; only the constructors make one.
type StartKind struct{ startKind uint8 }

const (
	startSame uint8 = 1
	startNew  uint8 = 2
)

// StartKindSame is a reconnect of the same turn (newTurn false).
func StartKindSame() StartKind { return StartKind{startKind: startSame} }

// StartKindNew is a new turn after the previous one stopped (newTurn true).
func StartKindNew() StartKind { return StartKind{startKind: startNew} }

// IsNew reports a new turn rather than a reconnect.
func (k StartKind) IsNew() bool { return k.startKind == startNew }

// known raises a defect on the zero kind.
func (k StartKind) known(op string) {
	if k.startKind == 0 {
		defect.Raise(op, "the zero StartKind")
	}
}

// WakeState says whether a Just me start was woken by a background task's report.
//
// The zero WakeState is no observation; only the constructors make one.
type WakeState struct{ wakeState uint8 }

const (
	wakeLive  uint8 = 1
	wakeWoken uint8 = 2
)

// WakeStateLive is an ordinary start.
func WakeStateLive() WakeState { return WakeState{wakeState: wakeLive} }

// WakeStateFromReport is a start woken by held background work's report.
func WakeStateFromReport() WakeState { return WakeState{wakeState: wakeWoken} }

// IsWoken reports the start was woken by background work.
func (w WakeState) IsWoken() bool { return w.wakeState == wakeWoken }

// known raises a defect on the zero observation.
func (w WakeState) known(op string) {
	if w.wakeState == 0 {
		defect.Raise(op, "the zero WakeState")
	}
}

// StartVerdict is what a seen start does to a meeting-turn mark.
//
// The zero StartVerdict is no verdict; only the decision makes one.
type StartVerdict struct{ startVerdict uint8 }

const (
	startVerdictBegin      uint8 = 1
	startVerdictContinue   uint8 = 2
	startVerdictSuperseded uint8 = 3
)

// StartVerdictBegin means a sent mark is seen starting: record the start and it is a meeting turn.
func StartVerdictBegin() StartVerdict { return StartVerdict{startVerdict: startVerdictBegin} }

// StartVerdictContinue means the same open turn was seen again: it stays a meeting turn with no change.
func StartVerdictContinue() StartVerdict { return StartVerdict{startVerdict: startVerdictContinue} }

// StartVerdictSuperseded means a later turn ends the mark: drop it and it is not this meeting's turn.
func StartVerdictSuperseded() StartVerdict { return StartVerdict{startVerdict: startVerdictSuperseded} }

// Begins reports the mark should be recorded as started.
func (v StartVerdict) Begins() bool { return v.startVerdict == startVerdictBegin }

// Continues reports the mark is unchanged and still a meeting turn.
func (v StartVerdict) Continues() bool { return v.startVerdict == startVerdictContinue }

// Superseded reports the mark should be dropped.
func (v StartVerdict) Superseded() bool { return v.startVerdict == startVerdictSuperseded }

// known raises a defect on the zero verdict.
func (v StartVerdict) known(op string) {
	if v.startVerdict == 0 {
		defect.Raise(op, "the zero StartVerdict")
	}
}

// TurnStartDecision is the exact branch table of a session seen working: a never-started mark begins; an open mark seen
// again without a new turn continues; anything started that has ended, or a new turn, supersedes the mark.
func TurnStartDecision(t Turn, kind StartKind) StartVerdict {
	t.known("meetingsession.TurnStartDecision")
	kind.known("meetingsession.TurnStartDecision")
	if t.AwaitingStart() {
		return StartVerdictBegin()
	}
	if t.IsOpen() && !kind.IsNew() {
		return StartVerdictContinue()
	}
	return StartVerdictSuperseded()
}

// JustMeStartVerdict is what a seen start does to a Just me mark.
//
// The zero JustMeStartVerdict is no verdict; only the decision makes one.
type JustMeStartVerdict struct{ justMeStartVerdict uint8 }

const (
	justMeVerdictBegin  uint8 = 1
	justMeVerdictReopen uint8 = 2
	justMeVerdictDrop   uint8 = 3
	justMeVerdictKeep   uint8 = 4
)

// JustMeStartVerdictBegin records the first start.
func JustMeStartVerdictBegin() JustMeStartVerdict {
	return JustMeStartVerdict{justMeStartVerdict: justMeVerdictBegin}
}

// JustMeStartVerdictReopen reopens an ended mark for the same held/woken work.
func JustMeStartVerdictReopen() JustMeStartVerdict {
	return JustMeStartVerdict{justMeStartVerdict: justMeVerdictReopen}
}

// JustMeStartVerdictDrop drops an ended mark on a new turn.
func JustMeStartVerdictDrop() JustMeStartVerdict {
	return JustMeStartVerdict{justMeStartVerdict: justMeVerdictDrop}
}

// JustMeStartVerdictKeep leaves the mark unchanged.
func JustMeStartVerdictKeep() JustMeStartVerdict {
	return JustMeStartVerdict{justMeStartVerdict: justMeVerdictKeep}
}

// Begins reports the first start should be recorded.
func (v JustMeStartVerdict) Begins() bool { return v.justMeStartVerdict == justMeVerdictBegin }

// Reopens reports the ended mark should be reopened for the same work.
func (v JustMeStartVerdict) Reopens() bool { return v.justMeStartVerdict == justMeVerdictReopen }

// Drops reports the mark should be deleted.
func (v JustMeStartVerdict) Drops() bool { return v.justMeStartVerdict == justMeVerdictDrop }

// Keeps reports no change is needed.
func (v JustMeStartVerdict) Keeps() bool { return v.justMeStartVerdict == justMeVerdictKeep }

// JustMeStartDecision is the exact branch table of a Just me session seen working.
func JustMeStartDecision(j JustMe, kind StartKind, wake WakeState) JustMeStartVerdict {
	j.known("meetingsession.JustMeStartDecision")
	kind.known("meetingsession.JustMeStartDecision")
	wake.known("meetingsession.JustMeStartDecision")
	if j.AwaitingStart() {
		return JustMeStartVerdictBegin()
	}
	if j.HasEnded() && kind.IsNew() {
		if wake.IsWoken() || j.IsHeld() {
			return JustMeStartVerdictReopen()
		}
		return JustMeStartVerdictDrop()
	}
	return JustMeStartVerdictKeep()
}
