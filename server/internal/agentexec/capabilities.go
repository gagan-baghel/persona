package agentexec

import (
	"context"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/sessionhost"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Family identifies an Agent independently of the launcher alias and account.
type Family string

// Protocol is how the adapter drives the Agent (terminal, ACP, app-server, ...).
// A single family can support several protocols on the same machine.
type Protocol string

type AdapterKey struct {
	Family   Family
	Protocol Protocol
}

// Binding keeps subsequent operations on the adapter and route that own the session.
type Binding struct {
	SessionID wireids.SessionID
	Launcher  string
	Adapter   AdapterKey
	Route     proto.SessionRouteRef
}

// Delivery identifies one input across retries, including a start's first message.
type Delivery struct {
	ClientMsgID wireids.ClientMsgID
	Text        string
	Images      []proto.Image
}

type StartParams struct {
	SessionID wireids.SessionID
	Dir       string
	Execution proto.ExecutionSpec
	Initial   Delivery
}

type Starter interface {
	Start(context.Context, LaunchPlan, StartParams) (Binding, error)
}

type Sender interface {
	// Send reports input delivery separately from completion of the turn.
	Send(context.Context, Binding, Delivery) (proto.MessageSendStatus, error)
}

type Interrupter interface {
	Interrupt(context.Context, Binding) error
}

type Stopper interface {
	Stop(context.Context, Binding) error
}

type Discoverer interface {
	Discover(context.Context) ([]proto.Session, error)
}

type HistoryReader interface {
	ReadHistory(context.Context, proto.ItemsWindowRequest) (proto.ItemsWindow, error)
}

type ModelCatalog interface {
	Models(context.Context, LaunchPlan) (proto.LauncherModels, error)
}

type UsageReader interface {
	ReadUsage(context.Context, proto.Launcher) ([]proto.UsageNodeAccount, error)
}

type HookInstaller interface {
	InstallHooks(context.Context, proto.Launcher) error
}

type Checkpointer interface {
	Checkpoint(context.Context, Binding) (sessionhost.Hosted, error)
}

type Restorer interface {
	Restore(context.Context, sessionhost.Hosted) (Binding, error)
}
