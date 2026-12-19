package assistantwire

import "time"

// WatchFallbackReason explains why a command watch became a timed wait.
type WatchFallbackReason string

const WatchFallbackApprovalRequired WatchFallbackReason = "approval_required"

// WaitRecheckState is the registration state returned by the wait tools.
type WaitRecheckState string

const (
	WaitRecheckParked         WaitRecheckState = "parked"
	WaitRecheckWaiting        WaitRecheckState = "waiting"
	WaitRecheckAlreadyWaiting WaitRecheckState = "already_waiting"
)

// WaitRecheckReceipt describes a recorded timed recheck in the MCP tool result.
type WaitRecheckReceipt struct {
	OK            bool                `json:"ok"`
	TodoID        TaskID              `json:"todo_id"`
	Until         time.Time           `json:"until"`
	State         WaitRecheckState    `json:"state"`
	WatchFallback WatchFallbackReason `json:"watch_fallback"`
	Instruction   string              `json:"instruction"`
}
