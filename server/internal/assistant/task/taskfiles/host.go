// Package taskfiles is the files a finished task hands over (#10511, docs/assistant/agent-work.md "Files a task hands
// over"): the paths a task's Agent names in its final reply, their copies from the Agent's computer to the computer of
// the conversation that hears of the task, what each task handed over so far, how a notice or a supervision message
// lists them, and the turn's whole answer they are read from. It moved out of the root package as one component
// (docs/server/architecture.md "The assistant root package"; a move announced on #19908): it reaches the rest of the
// assistant only through its Host, and the root reaches it only through its exported names.
//
//persona:layer application
package taskfiles

import (
	"context"

	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the task files take from the rest of the assistant: the node calls and the log, which are
// platform.Base's, and the reporting conversations, the settings' main conversation, the fleet's computers and the
// file transfers, each the root Service's member it names, narrowed to the values the task files read
// (docs/server/architecture.md "The assistant root package"). The root's task_files.go implements it.
type Host interface {
	// Call is a device.call to one of the user's machines, its answer read into out (nil: not read).
	Call(ctx context.Context, device, method string, params, out any) error
	// Logf writes to the assistant's log.
	Logf(format string, args ...any)

	// Reporting says whether conversation sid is a reporting conversation (Service.reporterOf).
	Reporting(ctx context.Context, sid string) bool
	// MainConversation is the main conversation of the assistant's settings; "" when there is none.
	MainConversation(ctx context.Context) string
	// SameMachine says whether a and b are one computer (Service.sameMachine).
	SameMachine(a, b string) bool
	// MachineHome is the home directory of computer id as the fleet knows it (Service.fleetMachine); "" when there is
	// no such computer.
	MachineHome(id string) string
	// ReadFile reads file p on computer machine (Service.readAttachment): its name and its bytes.
	ReadFile(ctx context.Context, machine, p string) (name string, data []byte, err error)
	// UploadFile writes data as name on computer machine to dest, a proto.UploadDest* (Service.uploadBytesInto), and
	// answers where it is.
	UploadFile(ctx context.Context, machine, name string, data []byte, dest string) (string, error)
	// LastTurnItems are the items of session sid's latest turn on machine (Service.lastTurnItems); false when they could
	// not be read.
	LastTurnItems(ctx context.Context, machine, sid string) ([]proto.Item, bool)
}

// Task is what the task files read of a task: its id, the conversation that opened it, its supervisor's conversation
// ("" when it is not supervised) and whether it is quiet. The root makes one of its to-do with NewTask.
type Task struct {
	id, origin, supervisor string
	quiet                  bool
}

// NewTask is task id, opened by conversation origin, supervised by conversation supervisor ("" when none), quiet when
// quiet.
func NewTask(id, origin, supervisor string, quiet bool) Task {
	return Task{id: id, origin: origin, supervisor: supervisor, quiet: quiet}
}

// Component is the task files on one Book. It keeps no state of its own: the root makes one on each use, on the Book
// its to-do book holds.
type Component struct {
	host Host
	book *Book
}

// New is the task files on h, reading and writing book.
func New(h Host, book *Book) *Component { return &Component{host: h, book: book} }
