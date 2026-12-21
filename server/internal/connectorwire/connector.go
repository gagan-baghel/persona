// The connector SPI: what a connector implements and what the hub hands it (docs/extensions/connectors.md). The
// framework (internal/connector) aliases every name here and keeps the logic that runs connectors.

package connectorwire

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Connector is what every connector provides: who it is.
type Connector interface {
	// ID names it everywhere: the key in hub.json, the prefix of its tools ("github_read"), InboxItem.Source.
	// Lowercase letters and digits only.
	ID() string
	// Name is for people: GitHub, Messages.
	Name() string
	// Manifest is what it declares (Check holds it to that).
	Manifest() Manifest
}

// States of a connector (Status.State).
const (
	StateOK = "ok"
	// StateStarting: the connector is starting or preparing its runtime environment; not ready yet, not broken.
	StateStarting      = "starting"
	StateNotConfigured = "not_configured"
	StateNotSignedIn   = "not_signed_in"
	StateNoPermission  = "no_permission"
	StateRateLimited   = "rate_limited"
	StateError         = "error"
	// StateDisabled: the user switched it off (Registry.SetEnabled): it does not run, offer tools or bring anything in.
	StateDisabled = "disabled"
)

// Stable in-process reason codes for Status.Reason when State alone is too coarse to tell "never set up" from a
// configured source that is temporarily or permanently broken. They are diagnosis codes for the server's own
// projection; clients see the mapped IntegrationAvailability reason instead.
const (
	// ReasonNeverConfigured: no credential or sign-in source has ever been chosen (the neutral connect entry).
	ReasonNeverConfigured = "never_configured"
	// ReasonOffline: a configured dependency (for example the computer supplying gh) is offline right now.
	ReasonOffline = "offline"
	// ReasonUnauthorized: a stored credential was rejected or revoked after setup.
	ReasonUnauthorized = "unauthorized"
	// ReasonSignedOut: a configured sign-in is missing or logged out (gh auth login gone, device login absent).
	ReasonSignedOut = "signed_out"
	// ReasonMissingMachine: the machine a connector was configured to read no longer exists.
	ReasonMissingMachine = "missing_machine"
	// ReasonMissingDependency: a required local program (for example gh) is not installed.
	ReasonMissingDependency = "missing_dependency"
	// ReasonBadConfiguration: the saved configuration is invalid (bad proxy, unknown host).
	ReasonBadConfiguration = "bad_configuration"
	// ReasonRuntimeError: the connector could not reach or read the service for another reason.
	ReasonRuntimeError = "runtime_error"
	// ReasonNoPermission: the account is signed in but lacks the required scopes/permissions.
	ReasonNoPermission = "no_permission"
)

// Status is how a connector is doing, for Settings › Connectors and the assistant: only an ok connector offers tools.
type Status struct {
	State string `json:"state"`
	// Reason is a stable in-process diagnosis code (see the Reason* constants); it is not serialized, because the
	// public projection maps it to an IntegrationAvailability reason.
	Reason string `json:"-"`
	// LoginRefused is an in-process observation of explicit credential rejection.
	// A signed-out display state may also mean the host computer is offline.
	LoginRefused bool `json:"-"`
	// RateLimitReset is the local retry time when the connector knows it.
	RateLimitReset time.Time `json:"-"`
	// Account is the account it reads as, for display (a GitHub login, "Messages on this Mac").
	Account string `json:"account,omitempty"`
	// Via says where the sign-in comes from ("gh login from <machine>").
	Via string `json:"via,omitempty"`
	// Error is one sentence for people when State is not ok (a neutral progress or wait sentence for StateStarting
	// or StateRateLimited, rather than an error: "The gh login on <machine> has expired…"); never a secret.
	Error string `json:"error,omitempty"`
	// Guide is how to fix it, a step a sentence, when the user can ("Open System Settings › …"); shown under Error.
	Guide []string `json:"guide,omitempty"`
	// GuideURL is an optional page the App can open for the fix (for example an
	// Open Platform permission page). Guide remains the localized explanation.
	GuideURL string `json:"guide_url,omitempty"`
	// MissingScopes names permissions the connector can identify as absent.
	MissingScopes []string     `json:"missing_scopes,omitempty"`
	LastSync      time.Time    `json:"last_sync,omitempty"`
	LastEvent     time.Time    `json:"last_event,omitempty"`
	SyncHealth    []SyncHealth `json:"sync_health,omitempty"`
}

// Accounts is a connector that knows how it is doing. Status answers from memory (it is called on every tool list
// and settings page): whatever finds out runs in the connector's own loop. A connector without it is always ok.
type Accounts interface {
	Status(ctx context.Context) Status
}

// ReadTools are tools that only read, offered to the assistant without asking the user (like lark_*). Every name
// starts with "<ID>_"; descriptions and schemas of built-in connectors are in prompts/mcp/<id>/ (docs/assistant/prompts.md).
type ReadTools interface {
	Tools() []proto.Tool
	Call(ctx context.Context, name string, args json.RawMessage) (string, error)
}

// Action is what the user is shown before a write: Visible says who will see it ("everyone on
// example-org/example-repo#12"), and the card always says so. Format says how the card draws the text Describe
// returns: FormatMarkdown for text the other side reads as Markdown (a GitHub comment), so the card shows it as it
// will read; empty (the default, and what a connector or extension that does not set it sends) keeps it literal.
type Action struct {
	Name    string `json:"name,omitempty"`
	Visible string `json:"visible,omitempty"`
	Format  string `json:"format,omitempty"`
}

// FormatMarkdown is the one Action.Format a card draws as Markdown (proto.Interaction.Format's "markdown"); any other
// value is literal text.
const FormatMarkdown = "markdown"

// Actions are tools that write (comment, send). They never run without the gate letting them through (Gate): by
// default the user allows each one on the phone.
type Actions interface {
	Actions() []proto.Tool
	// Describe turns the arguments into what the phone's card says (the conversation, the object, the full text to
	// send). It works offline: what it cannot look up it lists as given. An error refuses a call that could not run
	// before the user is asked.
	Describe(ctx context.Context, name string, args json.RawMessage) (Action, string, error)
	// Do runs it (the gate let it through), refusing arguments it cannot use as Describe does. A connector that knows
	// the id of the message it wrote also implements RefActions.
	Do(ctx context.Context, name string, args json.RawMessage) (string, error)
}

// DoResult is what a write answered: Text for the model, and MessageRef, the id of the message it wrote on the other
// side, when the connector knows one ("" when it does not).
type DoResult struct {
	Text       string
	MessageRef string
}

// RefActions is an Actions that can also say which message a write made (a comment's id, a mail's Message-ID), so that
// the sent-as-user ledger can name it (docs/extensions/connectors.md "Sent as the user"). It is not a capability: nothing is
// declared and Check does not look for it, the hub finds it by type assertion (Write). A connector without it keeps
// working, its writes just have no message ref. DoRef is Do with that id; Do's text is DoRef's.
type RefActions interface {
	Actions
	DoRef(ctx context.Context, name string, args json.RawMessage) (DoResult, error)
}

// Write runs the write name of a once the gate let it through: DoRef when the connector has one, else Do.
func Write(ctx context.Context, a Actions, name string, args json.RawMessage) (DoResult, error) {
	if r, ok := a.(RefActions); ok {
		return r.DoRef(ctx, name, args)
	}
	text, err := a.Do(ctx, name, args)
	return DoResult{Text: text}, err
}

// Options is a connector with settings of its own the user changes in the app (GitHub's: which CI failures, muted
// repositories): JSON both ways, shown in GET /api/v1/connectors, set with PUT …/{id}/settings {"options": …}.
// SetOptions refuses what it cannot use; the hub keeps what it accepted and gives it back at the next start.
type Options interface {
	Options() json.RawMessage
	SetOptions(json.RawMessage) error
}

// Events are changes the connector hears about as they happen (a realtime socket, a file that changed). Watch runs
// until ctx ends, calling changed with what changed; the hub restarts it with a backoff when it returns an error.
type Events interface {
	Watch(ctx context.Context, changed func(Scope)) error
}

// Scope is what changed (Events).
type Scope string

// Scopes of a change: the knowledge base's chats or items, or the inbox.
const (
	ScopeChats Scope = "chats"
	ScopeItems Scope = "items"
	ScopeInbox Scope = "inbox"
)

// Known says whether s is one of the scopes: one from a program or a machine is checked before the hub acts on it.
func (s Scope) Known() bool { return s == ScopeChats || s == ScopeItems || s == ScopeInbox }

// Runner is a connector with work of its own (checking its sign-in, polling): the hub runs it until ctx ends.
type Runner interface {
	Run(ctx context.Context)
}

// Machines is a connector that depends on one of the user's computers (a token read there, data on its disk): the
// hub tells it when one connects.
type Machines interface {
	MachineOnline(id string)
}

// Chats is a connector whose conversations the knowledge base reads chat by chat, each with its own cursor
// (Feishu's chats, Moments posts): one kbwire.Source per stream, its Name the prefix of its chats' ids (which never
// changes). Reading a conversation further back is History's (CapHistory), for the connectors whose conversations
// come through Archive.
type Chats interface {
	ChatSources() []kbwire.Source
}

// Items is a connector with documents, meetings, events… for the knowledge base's items.
type Items interface {
	ItemSource() kbwire.ItemSource
}
