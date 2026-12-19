package assistantwire

// ScheduleRunPhase is the execution evidence of one scheduled attempt. The
// older status field also describes delivery, so it cannot convey completion.
type ScheduleRunPhase string

const (
	ScheduleAccepted    ScheduleRunPhase = "accepted"
	ScheduleRunning     ScheduleRunPhase = "running"
	ScheduleUnconfirmed ScheduleRunPhase = "unconfirmed"
	ScheduleSucceeded   ScheduleRunPhase = "succeeded"
	ScheduleFailed      ScheduleRunPhase = "failed"
	ScheduleSkipped     ScheduleRunPhase = "skipped"
)

// Unresolved includes future phases. An absent phase is a legacy record.
func (p ScheduleRunPhase) Unresolved() bool {
	switch p {
	case "", ScheduleSucceeded, ScheduleFailed, ScheduleSkipped:
		return false
	default:
		return true
	}
}
