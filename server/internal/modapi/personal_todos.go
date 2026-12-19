package modapi

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	PersonalTodosPath = assistantwire.PersonalTodosPath
	// PersonalTodosModule is the id of the module that serves the personal checklist. While it is not loaded, Tasks is
	// the home of every to-do it would show (docs/assistant/todos.md "Personal to-dos module", #26743).
	PersonalTodosModule = "personal-todos"
)

// PersonalTodoPort lets the personal checklist use the canonical to-do ledger and import reminders.
type PersonalTodoPort interface {
	List(ctx context.Context) ([]PersonalTodo, error)
	Get(ctx context.Context, id PersonalTodoID) (PersonalTodo, error)
	Create(ctx context.Context, title, notes string, plan PersonalTodoPlan) (PersonalTodo, error)
	Edit(ctx context.Context, id PersonalTodoID, edit PersonalTodoEdit) (PersonalTodo, error)
	Delegate(ctx context.Context, id PersonalTodoID) (PersonalTodoDelegation, error)
	HandoffOffers(ctx context.Context, id PersonalTodoID, allConversations bool) (PersonalTodoHandoffOffers, error)
	Handoff(ctx context.Context, id PersonalTodoID, in PersonalTodoHandoffRequest) (PersonalTodoHandoffResult, error)
	Delete(ctx context.Context, id PersonalTodoID) error
	Someday(ctx context.Context, id PersonalTodoID, until PersonalTodoTime) (PersonalTodo, error)
	ClearSomeday(ctx context.Context, id PersonalTodoID) (PersonalTodo, error)
	Restore(ctx context.Context, id PersonalTodoID) (PersonalTodo, error)
	ImportReminders(ctx context.Context, items []ImportedReminder) (ReminderImportResult, error)
	Location(ctx context.Context) *time.Location
}

// PersonalTodoID is the same ID the legacy to-do API returns.
type PersonalTodoID = wireids.TodoID

// PersonalTodoDelegation identifies the task in the same manager as the checklist item.
type PersonalTodoDelegation struct {
	TaskID           assistantwire.TaskID          `json:"task_id"`
	MaterialReceipts []PersonalTodoMaterialReceipt `json:"material_receipts,omitempty"`
}

// PersonalTodoDigestID identifies the digest referenced by a material receipt.
type PersonalTodoDigestID string

// PersonalTodoMaterialReceipt identifies a source and carries the caller's read evidence when supplied.
type PersonalTodoMaterialReceipt struct {
	URL          string               `json:"url"`
	CanonicalRef string               `json:"canonical_ref,omitempty"`
	ReadRevision string               `json:"read_revision,omitempty"`
	DigestID     PersonalTodoDigestID `json:"digest_id,omitempty"`
	VerifiedAt   PersonalTodoTime     `json:"verified_at,omitzero"`
}

// PersonalTodo is the individual checklist item. A historical item with task work can be read here and edited for
// scheduling, while its content and completion remain managed by the task.
type PersonalTodo struct {
	ID               PersonalTodoID                `json:"id"`
	Title            string                        `json:"title"`
	Notes            string                        `json:"notes"`
	CreatedAt        time.Time                     `json:"created_at"`
	UpdatedAt        time.Time                     `json:"updated_at"`
	DoneAt           PersonalTodoTime              `json:"done_at,omitzero"`
	DueAt            PersonalTodoTime              `json:"due_at,omitzero"`
	DueDate          string                        `json:"due_date,omitempty"`
	RemindAt         PersonalTodoTime              `json:"remind_at,omitzero"`
	RemindedAt       PersonalTodoTime              `json:"reminded_at,omitzero"`
	Priority         string                        `json:"priority,omitempty"`
	SomedayUntil     PersonalTodoTime              `json:"someday_until,omitzero"`
	RestoredAt       PersonalTodoTime              `json:"restored_at,omitzero"`
	ScheduleOnly     bool                          `json:"schedule_only,omitempty"`
	Section          string                        `json:"section,omitempty"`
	Checklist        []PersonalTodoStep            `json:"checklist,omitempty"`
	Handoffs         []PersonalTodoHandoff         `json:"handoffs,omitempty"`
	LinkedTasks      []PersonalTodoLinkedTask      `json:"linked_tasks,omitempty"`
	MaterialReceipts []PersonalTodoMaterialReceipt `json:"material_receipts,omitempty"`
}

// PersonalTodoStepID identifies a step within a checklist.
type PersonalTodoStepID string

// PersonalTodoStep is a checkable step within a personal to-do.
type PersonalTodoStep struct {
	ID    PersonalTodoStepID `json:"id"`
	Title string             `json:"title"`
	Done  bool               `json:"done"`
}

// PersonalTodoLinkedTask is the summary of a Core Task linked to the checklist item.
type PersonalTodoLinkedTask struct {
	ID    assistantwire.TaskID        `json:"id"`
	Title assistantwire.TaskTitle     `json:"title"`
	Phase assistantwire.CoreTaskPhase `json:"phase"`
}

// PersonalTodoHandoffKind identifies a hand-off destination.
type PersonalTodoHandoffKind string

const (
	PersonalTodoHandoffMain         PersonalTodoHandoffKind = "main"
	PersonalTodoHandoffConversation PersonalTodoHandoffKind = "conversation"
	PersonalTodoHandoffAgent        PersonalTodoHandoffKind = "agent"
)

// PersonalTodoHandoff records an item sent to Main, a conversation or an Agent.
type PersonalTodoHandoff struct {
	assistantwire.SessionRef
	Kind  PersonalTodoHandoffKind `json:"kind"`
	Title string                  `json:"title,omitempty"`
	At    time.Time               `json:"at"`
}

// PersonalTodoHandoffOffers shares Inbox's discovery results. A null Main starts on the first send.
type PersonalTodoHandoffOffers struct {
	assistantwire.InboxHandoffOffers
	Main *assistantwire.SessionRef `json:"main"`
}

// PersonalTodoHandoffClientID is the client's stable operation ID for retries.
type PersonalTodoHandoffClientID string

// PersonalTodoHandoffRequest sends text to Main or records a delivery the client has already made.
type PersonalTodoHandoffRequest struct {
	Text     string                      `json:"text,omitempty"`
	ClientID PersonalTodoHandoffClientID `json:"client_id,omitempty"`
	Session  *assistantwire.SessionRef   `json:"session,omitempty"`
	Kind     PersonalTodoHandoffKind     `json:"kind,omitempty"`
	Title    string                      `json:"title,omitempty"`
}

// PersonalTodoHandoffResult returns the updated item and the original destination when reusing an operation.
type PersonalTodoHandoffResult struct {
	Item    PersonalTodo             `json:"item"`
	Session assistantwire.SessionRef `json:"session"`
	Reused  bool                     `json:"reused"`
}

// PersonalTodoPlan is the optional scheduling and checklist part of a write. Omitted fields keep their values.
// Null clears a reminder or due date. An empty string clears a section and an empty array clears a checklist.
type PersonalTodoPlan struct {
	DueAt            TodoDateInput                 `json:"due_at,omitzero"`
	DueDate          TodoDateInput                 `json:"due_date,omitzero"`
	RemindAt         TodoDateInput                 `json:"remind_at,omitzero"`
	Priority         *string                       `json:"priority"`
	Section          *string                       `json:"section,omitempty"`
	Checklist        []PersonalTodoStep            `json:"checklist,omitzero"`
	MaterialReceipts []PersonalTodoMaterialReceipt `json:"material_receipts,omitempty"`
}

// PersonalTodoEdit changes the supplied fields of one item.
type PersonalTodoEdit struct {
	PersonalTodoPlan
	Title *string                `json:"title"`
	Notes *string                `json:"notes"`
	Done  PersonalTodoCompletion `json:"done,omitzero"`
}

// ReminderExternalID is the identifier Apple Reminders gives an item.
type ReminderExternalID string

// ImportedReminder is the module's request item in the Apple Reminders batch format.
type ImportedReminder struct {
	ExternalID ReminderExternalID `json:"external_id"`
	Title      string             `json:"title"`
	Notes      string             `json:"notes"`
	DueAt      TodoDateInput      `json:"due_at,omitzero"`
	DueDate    TodoDateInput      `json:"due_date,omitzero"`
}

// ReminderImportResult counts what happened to the items in one import batch.
type ReminderImportResult struct {
	Created   int `json:"created"`
	Updated   int `json:"updated"`
	Unchanged int `json:"unchanged"`
	Skipped   int `json:"skipped"`
}

var (
	ErrPersonalTodoNotFound    = errors.New("personal to-do not found")
	ErrPersonalTodoInvalid     = errors.New("invalid personal to-do input")
	ErrPersonalTodoConflict    = errors.New("personal to-do operation conflicts with its current state")
	ErrPersonalTodoUnavailable = errors.New("personal to-do ledger unavailable")
	ErrPersonalTodoDelivery    = errors.New("personal to-do hand-off delivery")
)
