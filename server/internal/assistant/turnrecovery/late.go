package turnrecovery

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// LateTurnRecovery reports whether an already-stopped session just received a transient or
// mechanically recoverable turn error (such as asynchronous runtime_step_desync) once per turn.
func LateTurnRecovery(prevStatus string, wasLate bool, c proto.Session) (trigger, late bool) {
	has := c.TurnErrorKind == proto.TurnErrorTransient ||
		c.TurnErrorCode == proto.TurnErrorRuntimeStepDesync ||
		DesyncWords(c.TurnError)
	if !has || c.Status == proto.StatusWorking {
		return false, false
	}
	if prevStatus == proto.StatusDone || prevStatus == proto.StatusIdle {
		return !wasLate, true
	}
	return false, true
}

// PrematureDoneForLateTransient reports whether w recorded an unretired WorkDone triage on the
// same turn before an asynchronous transient turn error (such as runtime_step_desync) arrived.
func PrematureDoneForLateTransient(c proto.Session, w *proto.WorkState, transient bool) bool {
	if !transient || w == nil || w.Phase != proto.WorkDone || w.On != "" || !w.RetiredAt.IsZero() {
		return false
	}
	d := c.UpdatedAt.Sub(w.TurnAt)
	return d > -2*time.Second && d < 2*time.Second
}

// CanBackfillIdle reports whether a viewed (StateIdle) session qualifies for mechanical backfill:
// autonomous assistant sessions on any mechanical recovery, or any session on runtime_step_desync.
func CanBackfillIdle(c proto.Session, mechanical bool) bool {
	return mechanical && (c.Assistant || c.TurnErrorCode == proto.TurnErrorRuntimeStepDesync || DesyncWords(c.TurnError))
}

// DesyncRetryAllowed reports whether a runtime_step_desync turn may continue automatically.
func DesyncRetryAllowed(c proto.Session, retries int) bool {
	return (c.TurnErrorCode != proto.TurnErrorRuntimeStepDesync && !DesyncWords(c.TurnError)) || retries < 1
}
