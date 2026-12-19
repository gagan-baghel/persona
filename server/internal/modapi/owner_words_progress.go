package modapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// OwnerWordsProgressPort is the progress conversation (docs/assistant/owner-utterances.md "Progress", #22923): when the
// owner comes back after a while, or asks how things are going, a run lists the tasks with new activity (code, cursors
// only), a new assistant conversation reads what the Agents did with the owner's words and writes, per line, a response
// and, per task, its progress, and one live card in the main chat shows them. What a line's response is and how far a
// task got are the models' judgments; the port only collects, stores, triggers, delivers and checks who calls.
//
// The module that hands it its background job (Run) makes the progress available; with none loaded, Start answers
// ErrOwnerWordsProgressUnavailable and the presence signal is ignored.
type OwnerWordsProgressPort interface {
	// Run is the progress's only loop, until ctx ends: it starts a run when the owner comes back after being away
	// longer than awayAfter makes of the module's stored setting (0: never on return), and when one is asked for
	// (Start). A second Run at the same time answers ErrOwnerWordsProgressRunning at once.
	Run(ctx context.Context, awayAfter func(stored json.RawMessage) time.Duration) error
	// Start starts a run now, which shows its card even when nothing is new; while one runs it answers that one.
	// A tool must pass its caller. Only the owner-checked HTTP route passes nil.
	Start(ctx context.Context, caller *ToolCall) (OwnerWordsProgressStart, error)
	// Presence tells the progress the owner's presence at at: an app came online, they spoke, or the last of their apps
	// went offline.
	Presence(at time.Time, kind OwnerPresence)

	// Read, Write and Finish are the run's own tools, answered only to the run's conversation (call names it).
	Read(ctx context.Context, call ToolCall, r OwnerWordsProgressRead) (string, error)
	Write(ctx context.Context, call ToolCall, w OwnerWordsProgressWrite) (string, error)
	Finish(ctx context.Context, call ToolCall, note string) (string, error)

	// Apply serves the owner's submit of the progress card's form (new tasks, unsure lines) on card key of conversation,
	// applying it at once instead of sending it to the chat; ours is false for any other card, which the caller serves
	// as it always does. It also serves the card's sort action (the owner hands what waits to be sorted to the main
	// chat) and the undo of what such a sort settled.
	Apply(conversation, key string, in wire.ViewActionInput) (serve http.HandlerFunc, ours bool)

	// SortItems, SortApply and SortDone are the tools of a sort the owner handed to the main chat, answered only to the
	// conversation that sort went to (call names it): the batch with the open tasks it may go to, settling items of it,
	// and the end of the sort (docs/assistant/owner-utterances.md "Sorting with Persona").
	SortItems(ctx context.Context, call ToolCall) (string, error)
	SortApply(ctx context.Context, call ToolCall, in OwnerWordsSortApply) (string, error)
	SortDone(ctx context.Context, call ToolCall) (string, error)
}

// OwnerWordsSortApply is what the main chat settles of a sort's batch (workspace_sorting_apply's arguments), one step an
// item.
type OwnerWordsSortApply struct {
	Items []OwnerWordsSortStep `json:"items"`
}

// OwnerWordsSortStep settles one item of the batch (Item, its id there): Do says how. Task is the open task it goes to
// (attach: an id the batch offers, or new:<item> for a task this sort created). Title names a task it creates, With
// the other items whose lines go into that task. Question is the exact question of an ask_user card the owner answered
// about this item: a step taken on their answer, which create and close require. Why is the reason, in the owner's
// language.
type OwnerWordsSortStep struct {
	Item     string           `json:"item"`
	Do       OwnerWordsSortDo `json:"do"`
	Task     string           `json:"task,omitempty"`
	Title    string           `json:"title,omitempty"`
	With     []string         `json:"with,omitempty"`
	Question string           `json:"question,omitempty"`
	Why      string           `json:"why"`
}

// OwnerWordsSortDo is how a step settles its item.
type OwnerWordsSortDo string

const (
	OwnerWordsSortAttach  OwnerWordsSortDo = "attach"   // its lines go to an open task
	OwnerWordsSortNotTask OwnerWordsSortDo = "not_task" // its lines are no task
	OwnerWordsSortKeep    OwnerWordsSortDo = "keep"     // a task the triage opened stays (it is no longer new)
	OwnerWordsSortCreate  OwnerWordsSortDo = "create"   // a new task, with its lines (and With's): on the owner's answer only
	OwnerWordsSortClose   OwnerWordsSortDo = "close"    // a task the triage opened is none: closed, on the owner's answer only
	OwnerWordsSortAsked   OwnerWordsSortDo = "asked"    // put to the owner on an ask_user card: the card says so
)

// OwnerWordsProgressAwayKey is the persona_settings key of the module setting that says how long away counts as away
// (hours, a number; 0 for never), which the core keeps and the module that runs the progress reads.
const OwnerWordsProgressAwayKey = "assistant.progress_away_hours"

// OwnerPresence is what the core saw of the owner's presence: the words are the core's own names for the signal.
type OwnerPresence string

const (
	OwnerPresenceOnline  OwnerPresence = "app_online"  // one of their apps came online
	OwnerPresenceSpoke   OwnerPresence = "user_spoke"  // they spoke in a conversation
	OwnerPresenceOffline OwnerPresence = "app_offline" // the last of their apps went offline
)

// What the progress answers when it cannot do it.
var (
	// ErrOwnerWordsProgressUnavailable: no loaded module runs the progress's loop (the Task Workspace is off).
	ErrOwnerWordsProgressUnavailable = errors.New("the progress of the owner's matters is not available")
	// ErrOwnerWordsProgressRunning: the progress's loop runs already.
	ErrOwnerWordsProgressRunning = errors.New("the progress of the owner's matters runs already")
	// ErrOwnerWordsProgressNotRun: the call does not come from the current run's conversation.
	ErrOwnerWordsProgressNotRun = errors.New("only the current progress run's conversation may use this tool")
	// ErrOwnerWordsNotSorting: the call does not come from the conversation the owner handed their latest sort to.
	ErrOwnerWordsNotSorting = errors.New("only the conversation the owner handed the items to sort to may use this tool, while they are pending")
)

// OwnerWordsProgressStart is what a request for a run got: a run started now (Started) or one already under way.
type OwnerWordsProgressStart struct {
	Started bool
	// Tasks is how many tasks the run reads; Waiting how many more it leaves for the next run.
	Tasks, Waiting int
}

// OwnerWordsProgressRead is the run's read of one listed task (workspace_progress_read's arguments).
type OwnerWordsProgressRead struct {
	Task assistantwire.TaskID `json:"task"`
}

// OwnerWordsProgressWrite is what the run's model writes for one listed task: per line a response, the task's progress,
// and the decisions it put to the owner (workspace_progress_write's arguments). Read is the token its read of the task
// gave, naming how far it read each session; writing it moves those cursors.
type OwnerWordsProgressWrite struct {
	Task      assistantwire.TaskID    `json:"task"`
	Read      string                  `json:"read,omitempty"`
	Responses []OwnerWordsResponse    `json:"responses,omitempty"`
	Progress  *OwnerWordsTaskProgress `json:"progress,omitempty"`
	Decisions []OwnerWordsDecision    `json:"decisions,omitempty"`
}

// OwnerWordsResponse is what an Agent did with one of the owner's lines, in a sentence or two, and its kind.
type OwnerWordsResponse struct {
	Utterance OwnerUtteranceID       `json:"utterance"`
	Summary   string                 `json:"summary"`
	Kind      OwnerWordsResponseKind `json:"kind"`
}

// OwnerWordsResponseKind is the model's word for where a line stands, used only to order the card.
type OwnerWordsResponseKind string

const (
	OwnerWordsResponseWaitingOnYou OwnerWordsResponseKind = "waiting_on_you" // the Agent waits for the owner
	OwnerWordsResponseWorking      OwnerWordsResponseKind = "working"        // the Agent works on it
	OwnerWordsResponseAnswered     OwnerWordsResponseKind = "answered"       // the Agent answered it
	OwnerWordsResponseNoAnswer     OwnerWordsResponseKind = "no_answer"      // nothing came of it
	OwnerWordsResponseSettled      OwnerWordsResponseKind = "settled"        // needs nothing more
)

// OwnerWordsTaskProgress is a task's rolling summary, its state, and what it is stuck on or waits for.
type OwnerWordsTaskProgress struct {
	Summary string              `json:"summary"`
	State   OwnerWordsTaskState `json:"state"`
	On      string              `json:"on,omitempty"`
}

// OwnerWordsTaskState is the model's word for how far a task got.
type OwnerWordsTaskState string

const (
	OwnerWordsTaskWorking       OwnerWordsTaskState = "working"         // under way
	OwnerWordsTaskWaitingOnYou  OwnerWordsTaskState = "waiting_on_you"  // waits for the owner
	OwnerWordsTaskDoneForReview OwnerWordsTaskState = "done_for_review" // done, waiting for the owner to look
	OwnerWordsTaskStuck         OwnerWordsTaskState = "stuck"           // stuck, on what On says
)

// OwnerWordsDecision is a decision the run put to the owner as a question card in its conversation: the question and
// its options, which the live card shows and opens.
type OwnerWordsDecision struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
}

// NoOwnerWordsProgress is the progress where there is none (no queue of the owner's words, no kernel): every call
// answers it is unavailable, and no card is its.
type NoOwnerWordsProgress struct{}

var _ OwnerWordsProgressPort = NoOwnerWordsProgress{}

func (NoOwnerWordsProgress) Run(context.Context, func(json.RawMessage) time.Duration) error {
	return ErrOwnerWordsProgressUnavailable
}

func (NoOwnerWordsProgress) Start(context.Context, *ToolCall) (OwnerWordsProgressStart, error) {
	return OwnerWordsProgressStart{}, ErrOwnerWordsProgressUnavailable
}

func (NoOwnerWordsProgress) Presence(time.Time, OwnerPresence) {}

func (NoOwnerWordsProgress) Read(context.Context, ToolCall, OwnerWordsProgressRead) (string, error) {
	return "", ErrOwnerWordsProgressUnavailable
}

func (NoOwnerWordsProgress) Write(context.Context, ToolCall, OwnerWordsProgressWrite) (string, error) {
	return "", ErrOwnerWordsProgressUnavailable
}

func (NoOwnerWordsProgress) Finish(context.Context, ToolCall, string) (string, error) {
	return "", ErrOwnerWordsProgressUnavailable
}

func (NoOwnerWordsProgress) Apply(string, string, wire.ViewActionInput) (http.HandlerFunc, bool) {
	return nil, false
}

func (NoOwnerWordsProgress) SortItems(context.Context, ToolCall) (string, error) {
	return "", ErrOwnerWordsProgressUnavailable
}

func (NoOwnerWordsProgress) SortApply(context.Context, ToolCall, OwnerWordsSortApply) (string, error) {
	return "", ErrOwnerWordsProgressUnavailable
}

func (NoOwnerWordsProgress) SortDone(context.Context, ToolCall) (string, error) {
	return "", ErrOwnerWordsProgressUnavailable
}
