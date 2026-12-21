// Package agentswitch moves the owner's running Claude Code agents to another launcher, as the assistant's
// agent_switch tool (#5973: one agent, now, going on with it) and agents_switch tool (#6008: many at once, each as its
// state allows) do. A busy agent's switch waits in a queue, saved under a settings key, until its turn ends. It moved
// out of the root package as one component (docs/server/architecture.md "The assistant root package"): it reaches the
// rest of the assistant only through its Host, and the root reaches it only through its exported names. The queue is
// the Service's switchQ field, which the root hands to New; the tasks, the cards, the phone's confirmation and the
// computers' devices stay in the root.
//
//persona:layer application
package agentswitch

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the agents switch takes from the rest of the assistant (docs/server/architecture.md "The assistant
// root package"): the platform.Base methods it uses (Store, Logf, Call, Hello, Device, DeviceList, Sessions), named
// here rather than embedding the whole base, the agents and the cards the fleet lists, the phone's confirmation, and
// narrow answers from what stays in the root. The root's agent_switch.go implements it.
type Host interface {
	// Store is the assistant's durable state, where the queue is saved; nil when there is none.
	Store() platform.Store
	// Logf writes to the assistant's log.
	Logf(format string, args ...any)
	// Call calls method on computer device's node.
	Call(ctx context.Context, device, method string, params, out any) error
	// Hello is what the hub said about the owner (the locale the continuation is written in).
	Hello(ctx context.Context) assistantwire.Hello
	// Device is the computer id names, as the hub lists it; false when the hub has none.
	Device(ctx context.Context, id string) (assistantwire.Device, bool)
	// DeviceList is the owner's computers, as the hub lists them.
	DeviceList(ctx context.Context) []assistantwire.Device
	// Sessions is machine's sessions, as its node lists them.
	Sessions(ctx context.Context, machine string) ([]proto.Session, error)
	// FindAgent resolves agent id (a full id, a prefix or an exact alias) on computer machine, without a caller's scope,
	// or says why it cannot.
	FindAgent(ctx context.Context, machine, id string) (assistantwire.Device, proto.Session, error)
	// MachineByName is the computer by its id, else by its name or ssh alias (any case); false when there is none.
	MachineByName(ctx context.Context, name string) (assistantwire.Device, bool)
	// DecoratedSession is machine's session sid with the assistant's decorations on it; false when there is none.
	DecoratedSession(machine, sid string) (proto.Session, bool)
	// PendingInteractions are the cards waiting for the owner.
	PendingInteractions() []proto.Interaction
	// SessionUnresolvedApproval says whether agent c has an unresolved approval or owner interaction.
	SessionUnresolvedApproval(c proto.Session) bool
	// ConfirmOutbound asks the owner on the phone to let tool's words go out, when the privacy boundary says so:
	// whether they may go, and how the card ended when one was asked.
	ConfirmOutbound(ctx context.Context, machine, self, tool, text, summary string, input json.RawMessage) (bool, string, error)
	// OutboundNotDone is what the tool tells the model when ConfirmOutbound did not let it go (outcome: how the card
	// ended): declined when the owner declined it, else that nobody answered; nothing says what did not happen.
	OutboundNotDone(outcome, declined, nothing string) string
	// SendParams are an agent_send's session.send parameters.
	SendParams(session, text string, dismissNotice bool) map[string]any
	// ExitText says whether text is only an agent's own command to quit (/exit, /quit).
	ExitText(text string) bool
	// AutoContinueSource marks a continuation the hub wrote, apart from the owner's own Retry or Continue.
	AutoContinueSource() *proto.MessageSource
	// StoppedAgent says whether c is an agent that has stopped and is read-only (node stopped.go).
	StoppedAgent(c proto.Session) bool
	// Stopped says whether nothing runs agent c now: it stopped, or its terminal went.
	Stopped(c proto.Session) bool
	// LauncherScopeErr refuses launcher on computer machine when it is a provider out of the computer's scope (the
	// models' check); nil for every other launcher.
	LauncherScopeErr(ctx context.Context, machine, launcher string) error
	// SupervisedElsewhere says whether a conversation other than self supervises the task agent c on am works for (its
	// words then go as a side conversation); an error when that cannot be read.
	SupervisedElsewhere(ctx context.Context, self string, am assistantwire.Device, c proto.Session) (bool, error)
	// NodeReady says whether this manager connects computer id (connected) and, when it does, whether its node
	// announced capability (announced).
	NodeReady(id, capability string) (connected, announced bool)
}

// Component is the agents switch on its queue. It holds no state of its own, so the root makes one on each use.
type Component struct {
	host Host
	q    *Queue
}

// New is the agents switch on h, keeping its queued switches in q.
func New(h Host, q *Queue) *Component { return &Component{host: h, q: q} }
