// Package knowledge is the assistant's knowledge base (docs/assistant/knowledge.md): the engine's loop and lanes, its
// routes and bus methods, the sources it archives, the posts and owner identities it keeps, and the choice of what is
// brought in. It moved out of the root package as one component (#22547): it reaches the rest of the assistant only
// through its Host, and the root reaches it only through its exported methods.
//
//persona:layer application
package knowledge

import (
	"context"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/knowledgeuihost"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

// Host is what the knowledge base takes from the rest of the assistant: the platform's base, and the few things it
// asks of the other parts, each declared here by what it needs (docs/server/architecture.md "The assistant root
// package"). The root's knowledge_wire.go implements it.
type Host interface {
	platform.Base

	// HandleFallback serves an internal path-only fallback the hub does not relay, which the kernel's Route takes
	// no pattern for (module.go). The routes the hub relays go through the kernel instead.
	HandleFallback(pattern string, fn http.HandlerFunc)

	// Connected: the assistant is connected to the hub now (true for a hub that cannot tell).
	Connected() bool
	// EventPublisher is the hub's publisher of the typed kb events; nil for a hub that has none (in-process embedders).
	EventPublisher() EventPublisher

	// Owner is the owner's name for the models' prompts.
	Owner(ctx context.Context) string
	// OwnerLanguage is the owner's language, for a recording that says none.
	OwnerLanguage() i18n.Lang
	// SavedZone is the user's time zone from the saved settings; false while they cannot be read.
	SavedZone(ctx context.Context) (*time.Location, bool)
	// SavedOwnerAliases are the owner's aliases from the saved settings; false while they cannot be read.
	SavedOwnerAliases(ctx context.Context) ([]string, bool)
	// TopicsNow: the topics lane is on.
	TopicsNow() bool
	// ModuleSwitch is the modules row as the provider seams read it.
	ModuleSwitch() moduleswitch.Set
	// PurposeModel is the model client of a purpose (the models' part).
	PurposeModel(id string) *ai.Client

	// ExtensionGrant is what extension ext was granted of the owner's information.
	ExtensionGrant(ctx context.Context, ext string) DocGrant

	// OpenTodoProjects are the project slugs unfinished to-dos are filed under; an error while the to-dos cannot be
	// read.
	OpenTodoProjects(ctx context.Context) ([]string, error)
	// InboxOfKBChat are the Inbox's items of a knowledge-base chat.
	InboxOfKBChat(ctx context.Context, c *kb.Chat) []ChatInboxItem

	// The recording module's part (recording_host.go and the meeting files).
	AttendResume(e *kb.Engine)
	DaySent(ctx context.Context, e *kb.Engine, p assistantwire.KBDayParams) (assistantwire.KBDayResult, error)
	EveningClock() (int, int)
	FinalPasses(ctx context.Context)
	HubSweep(e *kb.Engine)
	MeetingRoomsSweep(ctx context.Context, e *kb.Engine)
	MinutesDaysNow() int
	RecordingAudioDaysNow() int
	RecordingHook(e *kb.Engine)
	RecordingOn() bool
	RecordingRoutes(engine func(http.ResponseWriter, *http.Request) *kb.Engine)
	RecordingTextDaysNow() int
	RecordingWait(d time.Duration)
	TranscriptionReadyCached() bool
	// TaskLessonRoutes serves the task lessons' routes over the knowledge base (task_lessons.go).
	TaskLessonRoutes(engine func(http.ResponseWriter, *http.Request) *kb.Engine)

	// HistoryNotice pushes the knowledge history import's notice to the owner, counted as the import's card
	// (knowledge_ui.go; the root's card_layers.go).
	HistoryNotice(ctx context.Context, title, body string)
	// OutageNotice sends and records a P1 notice about a sustained model failure.
	OutageNotice(ctx context.Context, id, title, body string) error
}

// EventPublisher publishes the typed kb events (assistantwire.EventKBChanged, EventKBForgotten) to the hub; they never
// enter the public ws.broadcast path.
type EventPublisher interface {
	KBEvent(event string, params any) error
}

// DocGrant is what an extension was granted of the owner's information (Host.ExtensionGrant), as the assistant's usage
// rules read it. nil is no grant at all: every sensitive document is hidden from it.
type DocGrant interface {
	// Hides says whether a sensitive document (DocSensitive) of this sensitivity and category is hidden from the
	// extension.
	Hides(sensitive bool, category string) bool
}

// Options is where the assistant keeps the knowledge base.
type Options struct {
	// Dir is the data directory (~/.persona/data, the hub's own when the assistant runs beside it); "": none.
	Dir string
	// KeyDir holds handles.key, the key of the senders' identity hints (kb/handles.go); "": none are kept.
	KeyDir string
}

// Component is the assistant's knowledge base: its engine, loop, routes and bus methods, with the state that was the
// Service's (kb, kbDisk and the history import's layer).
type Component struct {
	host Host
	// kernel is what the assistant's kernel registered this component through (module.go): its routes go through
	// it, and their handlers read Full and BodyError from it. nil until Module.Register runs.
	kernel *seam.Kernel
	kb     kbState
	kbDisk kbDiskUse
	outage kbOutage
	// ui is the trusted history driver (knowledge_ui.go): nil without the module, set once by
	// LoadUI as the assistant starts, before its loops run, so it is read without a lock; a test that sets it runs no
	// loop that reads it.
	ui           knowledgeuihost.Layer
	historyHost  HistoryProvider
	historyBound bool
}

// New is the knowledge base kept as o says (Dir "": none) on h; it opens when it is first needed (Get).
func New(h Host, o Options) *Component {
	c := &Component{host: h}
	c.kb.kick = make(chan struct{}, 1)
	c.kb.wake = make(chan struct{}, 1)
	c.kbHistoryInit()
	c.kb.dir, c.kb.keyDir = o.Dir, o.KeyDir
	return c
}
