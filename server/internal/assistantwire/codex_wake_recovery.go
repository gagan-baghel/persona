package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// CodexWakeRecovery is the manager-persisted state of one bounded Codex goal-resume episode. It is internal to
// supervision storage and is not sent to clients.
type CodexWakeRecovery struct {
	MachineID     wireids.MachineID
	SessionID     wireids.SessionID
	Generation    string
	Attempts      int
	Done          bool
	Alerted       bool
	LastError     GoalSyncError
	NextAttemptAt time.Time
	UpdatedAt     time.Time
}

// CodexWakeResult reports one recovery step and whether terminal escalation is new.
type CodexWakeResult struct {
	State CodexWakeRecovery
	Alert bool
}

// CodexWakeSession identifies one Agent session.
type CodexWakeSession struct {
	Machine wireids.MachineID
	Session wireids.SessionID
}
