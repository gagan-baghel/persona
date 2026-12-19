// Package recovery is the supervised task's restart recovery: the checkpoint of a supervised task's Agent that is
// observed working, its reset when the task is done, and the sweep that finds the Agents a manager or computer restart
// interrupted and, on todo/runtime's ledger, resumes them or reports them to the supervisor (#16099). It moved out of
// the root package as one component (docs/server/architecture.md "The assistant root package"; step 4 of the plan on
// #19908): it reaches the to-do book, the open asks, the starts on their way, the supervisor's wake and a stopped
// Agent's resume only through its Host, and the root reaches it only through its exported names.
//
//persona:layer application
package recovery

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	todoruntime "github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the restart recovery takes from the rest of the assistant: the platform's base, and what it asks of the
// to-do book, the asks, the task starts, the sessions, the supervisor and the feed, each the root Service's member it
// names, narrowed to the values the recovery reads (docs/server/architecture.md "The assistant root package"). The
// root's taskrecovery_wire.go implements it.
type Host interface {
	platform.Base

	// BootEpoch is this manager's boot epoch, stable for its lifetime, in-place restarts included
	// (Service.runtimeBootEpoch).
	BootEpoch() string
	// ActiveAgent says whether machine/session is to-do todoID's active, linked, supervised Agent, reading the to-do
	// book first (activeRecoveryAgent).
	ActiveAgent(ctx context.Context, todoID string, machine string, session string) (bool, error)
	// Task is rec's task after reading the to-do book: its conversation, and whether rec's Agent is still its active
	// supervised Agent and its supervision waits on nothing (no review state, wait, pending plan, check that needs the
	// owner or is done, or progress reported done); false for no such task.
	Task(ctx context.Context, rec db.TodoRecoveryState) (string, bool, error)
	// TaskNow is Task on the to-do book as it is now.
	TaskNow(rec db.TodoRecoveryState) (string, bool)
	// OpenAsks are the to-dos with an open ask of the owner (Service.todoAsks), by id.
	OpenAsks(ctx context.Context) map[string]bool
	// TaskStartOnWay says whether a start of task id's agent is on its way (Service.taskStartOnWay).
	TaskStartOnWay(id string) bool
	// SessionUnresolvedApproval says whether session c has an unresolved approval or owner interaction
	// (Service.sessionUnresolvedApproval).
	SessionUnresolvedApproval(c proto.Session) bool
	// SessionReceipt says whether the input to sent with its id landed in the session's recent turns
	// (Service.todoSessionReceipt).
	SessionReceipt(ctx context.Context, to todoruntime.Transport) (bool, error)
	// ReportToSupervisor queues the supervisor's wake for rec's interrupted task in the to-do Outbox
	// (Service.enqueueTodoWake).
	ReportToSupervisor(ctx context.Context, rec db.TodoRecoveryState) error
	// ResumeStopped resumes session on machine with prompt (its send params) when it is a stopped Agent, for the task in
	// conversation origin, and says whether it was one: an unreachable computer or a resume that is not allowed is not
	// sent (Service.resumeAndSend).
	ResumeStopped(ctx context.Context, origin string, machine string, session proto.Session, params map[string]any, prompt string) (bool, error)
	// LiveSendWait bounds the send to a live Agent (liveSendWait).
	LiveSendWait() time.Duration
	// SendUnknown says whether a failed send or resume may have reached the Agent (sendUnknown).
	SendUnknown(err error) bool
	// AppendFeedOnce adds the feed item id to conversation once (Service.appendFeedOnce), and says whether it is new.
	AppendFeedOnce(ctx context.Context, id string, conversation string, kind string, ref string, body any) (bool, error)
}

// Component is the restart recovery on a Host. It holds no state of its own: the checkpoints are the store's, and the
// tasks, asks and sessions are read through the Host at each call.
type Component struct {
	host Host
}

// New is the restart recovery on h.
func New(h Host) *Component { return &Component{host: h} }
