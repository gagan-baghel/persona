// Package records is the Core Task's record tools: the MCP tools through which a conversation reads and changes a
// task's records, its gates (task_gates), its links (task_links), its decisions (task_decisions) and its external run
// (task_external_run), with their argument checks, the owner's confirmation before a change, and their replies
// (docs/assistant/todos.md). It moved out of the root package as one component (docs/server/architecture.md "The
// assistant root package"; step 1 of the plan on #19908): it reaches the to-do book, the gates, the decisions store and
// the outbound confirmation only through its Host, and the root reaches it only through its exported names.
//
//persona:layer application
package records

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// Host is what the record tools take from the rest of the assistant: the platform's base, and what they ask of the
// to-do book, the gates, the links, the decisions store and the outbound confirmation, each the root Service's member it
// names, narrowed to the values the tools read (docs/server/architecture.md "The assistant root package"). The root's
// records_wire.go implements it.
type Host interface {
	platform.Base

	// ToolTask is the task a tool's arguments name (Service.taskToolTodo): its id, its title, and whether it is closed
	// (done or cancelled); db.ErrTodoNotFound when there is none.
	ToolTask(ctx context.Context, id assistantwire.TaskID) (taskID, title string, closed bool, err error)
	// ConfirmToolWrite asks the owner to allow a tool's change of the task titled title (Service.confirmOutbound); when it
	// is not allowed, refusal is what the conversation is told (todoNotAllowed).
	ConfirmToolWrite(ctx context.Context, machine, self, tool, title string, args json.RawMessage) (refusal string, ok bool, err error)
	// OutwardCall says whether ctx is that of a tool call from a conversation that writes to other people
	// (isOutwardReader).
	OutwardCall(ctx context.Context) bool

	// TaskGates are task id's gates as the task's details list them (Service.readTaskGates).
	TaskGates(ctx context.Context, id string) ([]assistantwire.TaskGateRecord, error)
	// AddTaskGate adds a gate to task id (Service.addTaskGate) and answers it as TaskGates lists it.
	AddTaskGate(ctx context.Context, id string, in assistantwire.TaskGateInput) (assistantwire.TaskGateRecord, error)
	// FinishTaskGate ends task id's gate blocker: removes it, or marks it satisfied by hand when satisfied
	// (Service.finishTodoBlocker).
	FinishTaskGate(ctx context.Context, id, blocker string, satisfied bool) error

	// TaskLinks are task id's links (Service.listTaskLinks).
	TaskLinks(ctx context.Context, id string) ([]assistantwire.TaskLinkRecord, error)
	// SaveTaskLink adds a link to task id, or updates one when not create (Service.saveTaskLink).
	SaveTaskLink(ctx context.Context, id string, in assistantwire.TaskLinkInput, create bool) (assistantwire.TaskLinkRecord, error)
	// DeleteTaskLink removes link linkID from task taskID (Service.deleteTaskLink).
	DeleteTaskLink(ctx context.Context, taskID, linkID string) error

	// DecisionStoreMissing is the root's error for a hub whose database does not keep the tasks' decisions
	// (errNoDecisionStore); nil when it keeps them.
	DecisionStoreMissing() error
	// TaskDecisions are task id's decisions in the store, the settled ones too when all; DecisionStoreMissing's error
	// when the store is gone by then.
	TaskDecisions(ctx context.Context, id string, all bool) ([]db.TodoDecisionRow, error)
	// NewTaskDecision is the outcome conversation self on machine records on task id, as the store keeps it: a new id,
	// the texts trimmed and clipped as every decision's are, and the time now.
	NewTaskDecision(id, question, choice, reason, machine, self string) db.TodoDecisionRow
	// SaveTaskDecision keeps row in the store and tells the apps (Service.saveTodoDecision); false when it was kept
	// already, and DecisionStoreMissing's error when the store is gone by then.
	SaveTaskDecision(ctx context.Context, row db.TodoDecisionRow) (bool, error)

	// PutTaskExternalRun links or updates (mode) task id's external run (Service.putTodoExternalRun), and answers the
	// task as written and whether it changed.
	PutTaskExternalRun(ctx context.Context, id string, run assistantwire.TodoExternalRun, mode string) (assistantwire.TaskWritten, bool, error)
	// ClearTaskExternalRun unlinks task id's external run (Service.clearTodoExternalRun), and answers the task as
	// written and whether it changed.
	ClearTaskExternalRun(ctx context.Context, id string) (assistantwire.TaskWritten, bool, error)
}

// Component is the record tools on a Host. It holds no state of its own: the records are the to-do book's and the
// store's, read and written through the Host at each call.
type Component struct {
	host Host
}

// New is the record tools on h.
func New(h Host) *Component { return &Component{host: h} }
