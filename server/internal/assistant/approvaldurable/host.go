// Package approvaldurable is the assistant's durable prepared approvals (#21461,
// docs/assistant/approval-clarification.md): a prepared card's durable descriptor, saved in prepared_approvals before
// the card shows, so that the owner's answer can still be carried out after the manager restarts; the executors that
// carry an answer out, by the descriptor's family; the claim before the one execution and the row's end after it; the
// restart's read and rehydration of a card that still waits, its end when it cannot come back, and the fail-closed
// reconcile of an execution a restart interrupted; and the descriptors of the assistant's own settings (one of its own
// or a batch of them, one the hub keeps). It moved out of the root package as one component
// (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only through its
// Host, and the root reaches it only through its exported names. A file or function a comment here names without a
// package is the root's unless this package declares it.
//
//persona:layer application
package approvaldurable

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the durable approvals take from the rest of the assistant: the platform's base and what they ask of
// the other parts, the hub among them, each one narrow question in values (docs/server/architecture.md "The
// assistant root package"). The fleet's pending cards and the approval journal stay the root's. The root's
// approvaldurable_wire.go implements it.
type Host interface {
	platform.Base

	// ApplyHubSetting carries out the setting the hub keeps for prepared card interactionID once the owner answered r
	// (fleet.approval_apply): approvalops.ErrStale when the hub finds it stale, approvalops.ErrNotApplied when the
	// hub keeps no settings (see HubKeepsSettings).
	ApplyHubSetting(ctx context.Context, interactionID string, r proto.Resolution) (string, error)
	// ApplyOwnSetting applies a persona_settings card's change to the assistant's own setting key, asked from call,
	// once the owner allowed it: approvalops.ErrStale when the change no longer reads as the card proposed it
	// (proposal, in lang, else the owner's language) or no longer has its effect (expectedDigest).
	ApplyOwnSetting(ctx context.Context, call assistantwire.ToolCall, interactionID string, resolution proto.Resolution, action string, key string, value json.RawMessage, lang string, proposal string, expectedDigest string) (string, error)
	// ApprovalWaitingWindow is how long a prepared card waits for its answer once the call that asked stopped waiting
	// (the root's approvalWaitingWindow, which tests shorten).
	ApprovalWaitingWindow() time.Duration
	// BatchSettingsHooks are the settings tool's hooks for a batch of the assistant's own settings asked from call.
	BatchSettingsHooks(call assistantwire.ToolCall) settings.BatchHooks
	// DiscardHubSetting drops the setting the hub keeps for prepared card interactionID, which ended (status) without
	// its answer being carried out (fleet.approval_discard); nothing when the hub keeps no settings.
	DiscardHubSetting(ctx context.Context, interactionID string, status string)
	// DiscardMessageSend is told that a card of the message send's family ended (status) without its answer being
	// carried out (the root's outbound sender, which records an owner's decline).
	DiscardMessageSend(ctx context.Context, d approvalops.Durable, status string)
	// ExecuteExternalSources executes a card of the external sources' family (internal/assistant/externalsources).
	ExecuteExternalSources(ctx context.Context, d approvalops.Durable, r proto.Resolution) (string, error)
	// ExecuteMessageSend executes a card of the message send's family (the root's outbound sender, whose
	// outbound_messages.go builds the card's descriptor).
	ExecuteMessageSend(ctx context.Context, d approvalops.Durable, r proto.Resolution) (string, error)
	// ExecuteRepositoryAdd executes a card of the repository binding's family (repository_add_tool.go's cards).
	ExecuteRepositoryAdd(ctx context.Context, d approvalops.Durable, r proto.Resolution) (string, error)
	// FinishJournal ends the approval journal's entry of durable card ix, which ended (status) without its answer
	// being carried out, with text for the conversation that asked.
	FinishJournal(ctx context.Context, ix proto.Interaction, status string, text string, finalized bool)
	// HasApprovalJournal says whether card ix has an approval journal entry.
	HasApprovalJournal(ctx context.Context, ix proto.Interaction) (bool, error)
	// HistoryTimeout bounds one read or write of a card's rows (the root's historyTimeout, which tests shorten).
	HistoryTimeout() time.Duration
	// HubKeepsSettings says whether the hub keeps the settings of prepared cards (the root's BusHub), so that a card
	// of the hub setting's family can be carried out or dropped after a restart.
	HubKeepsSettings() bool
	// LivePreparedCreatedAt is when card id, which this manager holds with a durable prepared approval, was created;
	// false when it holds no such card.
	LivePreparedCreatedAt(id string) (time.Time, bool)
	// RecordEnd records card ix's end (status, r) in the interaction history, by who the answer says ended it.
	RecordEnd(ix proto.Interaction, status string, r *proto.Resolution) error
	// RecordEndBy is RecordEnd with who ended it (by, a db.EndedBy*).
	RecordEndBy(ix proto.Interaction, status string, by string, r *proto.Resolution) error
	// RestoresItself says whether card ix comes back after a restart through code of its own (an outbound settings
	// card, an owner action proposal), not as a durable prepared approval.
	RestoresItself(ix proto.Interaction) bool
	// TellResolved tells the apps that a card ended (fleet.resolved).
	TellResolved(done assistantwire.FleetResolved)
}

// Component is the durable approvals: the executors by family, which a Service gets at their first use (the root's
// approvaldurable_wire.go).
type Component struct {
	host          Host
	preparedExec  preparedExecutorBook
	sendFacts     sendFactCoordinator
	coord         coordinationState
	composingMu   sync.Mutex
	composing     map[string]time.Time
	originLocksMu sync.Mutex
	originLocks   map[string]*originLockEntry
}

// New is the durable approvals on h.
func New(h Host) *Component { return &Component{host: h} }
