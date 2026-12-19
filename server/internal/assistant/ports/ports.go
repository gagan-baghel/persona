// Package ports is what the assistant needs of the parts around it, declared in its own terms: the hub (Hub, which
// the bus connection BusHub implements), the manager's own connections to the user's computers (Devices, which
// internal/devices implements) and the store's logical conversations (LogicalConversationStore and
// LogicalSwitchStore, which internal/db's DB implements). The root package (internal/assistant) names them
// through aliases where they were declared (hub.go, devices.go, logical_devices.go); a component that needs one
// names it from here, so that no root type is in its Host (docs/server/architecture.md "The assistant root
// package"). File and function names in the comments below are the root package's unless they name another package.
//
// These are not the platform's ports (internal/assistant/platform): those are what the assistant gives its
// components, and the root's *Service implements them; these are what the assistant takes from outside, and other
// packages implement them. The package declares interfaces only, including the HTTP handler Devices serves.
//
//persona:layer application
package ports

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/proto"
)

// Hub is everything the assistant asks of the hub.
type Hub interface {
	// Hello is manager.hello's answer: hub.json's assistant section (the defaults of the assistant's own settings) and
	// the machines. BusHub keeps the last one and takes manager.updated.
	Hello(ctx context.Context) (assistantwire.Hello, error)
	// DeviceCall is device.call {device, method, params}: a call to one of the user's machines (assistantwire.Device*).
	DeviceCall(ctx context.Context, p assistantwire.DeviceCall) (json.RawMessage, error)
	// CredentialRevoked checks the original sender before a kept message is delivered.
	CredentialRevoked(ctx context.Context, id string) (bool, error)
	// AppCall is app.call {app_id, method, params}: a call to an app the hub runs (App*).
	AppCall(ctx context.Context, p assistantwire.AppCall) (json.RawMessage, error)
	// NotifyRequest is notify.request {notification} → {ok, held?, reason?}: a push for the user. Held/reason say ln
	// mode kept it for the briefing instead of alerting the phone.
	NotifyRequest(ctx context.Context, p assistantwire.NotifyRequest) (assistantwire.NotifyResult, error)
	// Broadcast is ws.broadcast {message}: a live update the apps get as it is (assistant_schedule, assistant_feed,
	// task_plan). One way: nothing comes back.
	Broadcast(ctx context.Context, b assistantwire.Broadcast)
	// Snapshot is manager.snapshot: what the assistant reports for the apps. The hub caches the latest and shows it.
	Snapshot(ctx context.Context, s assistantwire.Snapshot) (assistantwire.SnapshotResult, error)
	// InboxChanged is inbox.changed: inbox items changed (inbox.go); the hub tells the extensions and the apps. One way.
	InboxChanged(ctx context.Context, c assistantwire.InboxChanged)
	// Tell is one of the manager's one-way events to the hub (fleet.*: what the apps get of the nodes, fleet.go);
	// an error: not connected.
	Tell(event string, params any) error
}

// Devices is the manager's own connections to the computers (internal/devices.Devices).
type Devices interface {
	// Hello takes manager.hello's answer (its devices section); BusUp is told once the connection is up.
	Hello(res json.RawMessage)
	BusUp()
	// Request and Event take the hub's devices.* calls and events (handled false: not one).
	Request(ctx context.Context, method string, params json.RawMessage) (any, bool, error)
	Event(name string, params json.RawMessage) bool
	// Handler serves the apps' routes on machines that are the manager's, the rest going to next.
	Handler(next http.Handler) http.Handler
	// Has: a machine by this id; CallNode calls its node (apierr.ErrOffline, rpc.ErrClosed, the node's errors).
	Has(id string) bool
	CallNode(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error)
	// SetKeep: the sessions each machine's node lists however quiet (the snapshot's profile).
	SetKeep(keep map[string][]string)
	// What the fleet reads of the machines (fleet_machines.go): every machine, one's id as the devices know it (an id
	// another one absorbed: that one), its sessions as its node listed them, when its node's connection began, the
	// token usage.
	List() []devices.Summary
	// ConnectedNodeIDs excludes a warm or suspended connection that cannot receive a call now.
	ConnectedNodeIDs() []string
	// Summary is List's entry for the machine id names (Canonical(id)'s), false when List has none: one machine,
	// without building the others.
	Summary(id string) (devices.Summary, bool)
	// Shown is whether a machine's list is its node's and until when it is shown as before while its node is away
	// (devices.Shown); false when there is no such machine.
	Shown(id string) (devices.Shown, bool)
	// MachineResources returns the retained system and latest sample, including a stale sample's timestamp.
	MachineResources(id string) (*proto.Machine, *proto.MetricSample, *bool)
	Canonical(id string) string
	// Sessions copies the whole list out: the caller owns its rows (not their slices, shared and never written into).
	Sessions(id string) ([]proto.Session, bool)
	// AppendSessions is Sessions appended to dst: a reader that copies the same machine's list again and again passes
	// its last copy as dst[:0] and keeps one array (fleetlive's Loop).
	AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool)
	// SessionsWhere copies out only the sessions keep accepts, read in place under the devices' lock (keep must not
	// change or keep them, nor call the devices): a view that keeps a few rows of a busy machine copies only those.
	SessionsWhere(id string, keep func(*proto.Session) bool) ([]proto.Session, bool)
	Session(id, session string) (proto.Session, bool)
	// Watched: the hub watches the session for its apps (session.watch), so one has it open.
	Watched(id, session string) bool
	ConnectedAt(id string) time.Time
	Usage() assistantwire.UsageSummary
	// CapacitySnapshot is the account-pool capacity view for scheduling (proto.CapacitySnapshot): how many
	// subscription accounts of each upstream provider are schedulable now and when the nearest one recovers.
	// Read-only, from the manager's in-memory caches; the zero value when no pool is configured.
	CapacitySnapshot(ctx context.Context) proto.CapacitySnapshot
	// UsageAccounts is the merged subscription accounts with their 5 h / 7 d windows (proto.UsageAccount), for the
	// pace-based headroom a tier's candidates are scored by (candidate_headroom.go). Read-only, from the same cache as
	// CapacitySnapshot; nil when nothing is known.
	UsageAccounts(ctx context.Context) []proto.UsageAccount
	// UsageGatewayAccounts is the account-pool gateways' account list as last read (proto.GatewayAccounts), for a
	// gateway pool's headroom when its accounts carry no window numbers (candidate_headroom.go). Never reads a gateway.
	UsageGatewayAccounts() proto.GatewayAccounts
	// UsageGatewaySourceForURL returns the unique enabled gateway usage source id whose configured URL matches
	// baseURL, for mapping launchers with custom ANTHROPIC_BASE_URL to their gateway pool without exposing URLs/keys.
	UsageGatewaySourceForURL(baseURL string) (string, bool)
	// GatewayRetryAt uses a bound, complete gateway inventory with fresh account observations. Zero means no hold.
	GatewayRetryAt(source, provider string, now time.Time) time.Time
	// Follow has the node send the manager a session's items and text as they are made (on), or stop.
	Follow(ctx context.Context, machine, session string, on bool) error
	// SetAttention hands over Persona Link's "Needs you" summary (fleetlive/fleet_attention.go) on every look; it goes
	// on to the computers only when it changed.
	SetAttention(a link.Attention)
	// LinkRang waits, within one deadline and while ctx lasts, for one of the manager's Persona Link desktops to have
	// confirmed it handed card's notification to Notification Center: false at once while there is none
	// (notifyInteraction).
	LinkRang(ctx context.Context, card string, within time.Duration) bool
	// HeldMessages are the owner's messages held for machine's Agents while it was away (internal/devices held.go,
	// #10661), by session id, oldest first, worded in lang for their rows; nil when there are none.
	HeldMessages(machine string, lang i18n.Lang) map[string][]proto.UndeliveredMessage
	// HeldRetry and HeldDelete are Retry and Delete on held message msg of session sid, whatever its machine: the
	// assistant's undelivered routes, which older apps call for every row, end there for one they do not keep.
	// found is false when no machine holds such a message; err is an *rpc.Error coded for the app otherwise.
	HeldRetry(ctx context.Context, sid, msg string) (found bool, err error)
	HeldDelete(ctx context.Context, sid, msg string) (found bool, err error)
	// AgentTransfer moves a file or a folder from one computer to another for file_transfer (devices agent_transfer.go,
	// file_transfer.go), answering once the target has it; the error is a *devices.AgentTransferError when it did not
	// happen.
	AgentTransfer(ctx context.Context, t devices.AgentTransfer) (devices.AgentTransferResult, error)
}

// LogicalConversationStore is the store's logical conversations (internal/db's DB): their rows and aliases, the
// execution leases and epochs, a switch's segments, and the inputs queued for a conversation.
type LogicalConversationStore interface {
	LogicalConversation(context.Context, string, string) (*db.LogicalConversation, error)
	LogicalConversations(context.Context) ([]db.LogicalConversation, error)
	AdoptConversationAliases(context.Context, string, string, string, string, string, []string) error
	// Execution authority (#18578): short transactions only, never a callback held open across I/O.
	AcquireConversationLease(context.Context, db.ConversationLeaseRequest) (*db.ConversationLease, *db.LogicalConversation, error)
	RenewConversationLease(context.Context, *db.ConversationLease, time.Duration) (time.Time, error)
	ReleaseConversationLease(context.Context, *db.ConversationLease) error
	CheckConversationEpoch(context.Context, string, string, int64) (*db.LogicalConversation, error)
	BeginConversationSwitch(context.Context, string, string, db.ConversationSwitch) error
	PrepareConversationSegment(context.Context, string, string, string, logwire.Segment, db.SegmentRoute, int) error
	ActivateConversationSegment(context.Context, string, string, string, int64) error
	ConversationSwitch(context.Context, string, string, string) (*db.ConversationSwitch, error)
	ObserveConversationSource(context.Context, string, string, string) error
	ObserveConversationRevision(context.Context, string, string, int64) error
	ConversationSegmentClosed(context.Context, string) error
	EnqueueConversationInput(context.Context, string, string, string, int64, json.RawMessage) error
	ConversationInputReceipt(context.Context, string, string, string, json.RawMessage) (string, error)
	ClaimConversationInput(context.Context, string, string, int64) (*db.ConversationInput, error)
	ResolveConversationInput(context.Context, string, string, string, string) error
}

// LogicalSwitchStore is LogicalConversationStore with what a conversation's switch, its delivery and its handoff read
// and write: the prepared candidates, preparations and sessions, the handoffs, the inputs still pending, accepting or
// cancelling a switch, and the closures.
type LogicalSwitchStore interface {
	ResolveConversationDelivery(context.Context, string, string, string, int64, string, string) error
	RequeueConversationInput(context.Context, string, string, string, int64, string) error
	RecordConversationPreparedCandidate(context.Context, db.ConversationPreparedCandidate) error
	ConversationPreparedCandidates(context.Context) ([]db.ConversationPreparedCandidate, error)
	ConversationPreparedCandidateDone(context.Context, string, string) error
	LogicalConversationStore
	PutConversationHandoff(context.Context, string, string, string, json.RawMessage) error
	ConversationPreparation(context.Context, string, string, string) (json.RawMessage, bool, error)
	ConversationPendingHandoff(context.Context, string, string, string) (json.RawMessage, error)
	ClearConversationPreparedSupervision(context.Context, string, string, string) error
	ClaimConversationPreparation(context.Context, string, string, string, string) (bool, error)
	ConversationPreparedSession(context.Context, string, string, string, string, int64) (string, error)
	ResolveConversationPreparation(context.Context, string, string, string, string, string) error
	ConversationUnresolvedInput(context.Context, string, string) (*db.ConversationInput, error)
	ConversationInputPending(context.Context, string, string) (bool, error)
	// ConversationsWithPendingInput is ConversationInputPending for every conversation at once (logicalSweep, #22290).
	ConversationsWithPendingInput(context.Context) (map[[2]string]bool, error)
	AcceptIdleConversationSwitch(context.Context, string, string, string, int64) (bool, error)
	CancelConversationSwitch(context.Context, string, string, string, int64, string) (bool, error)
	NoteConversationSwitchError(context.Context, string, string, string, string) error
	ConversationClosures(context.Context) ([][2]string, error)
	ConversationClosureDone(context.Context, string, string) error
}
