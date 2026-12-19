// Package nodecallback enforces the shared, closed-set method policy and
// host-bound execution fence for machine extension callbacks relayed through
// the node connection. Extended non-KB callbacks remain disabled by default.
//
//persona:layer application
package nodecallback

import (
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	contract "github.com/nwverse/persona/server/internal/extension/hostmodule"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	CategoryKB             = "kb"
	CategoryStorage        = "storage"
	CategorySecrets        = "secrets"
	CategoryMachines       = "machines"
	CategoryAgent          = "agent"
	CategoryCrossExtension = "cross_extension"

	ScopeStorage = "storage"
)

// MethodPolicy describes the shared hub and node admission rule for one host
// method. Fields are unexported; callers inspect them through accessors.
type MethodPolicy struct {
	method   string
	scope    string
	category string
	nodeSafe bool
	legacyKB bool
	optInV1  bool
}

// Method returns the canonical RPC method name.
func (p MethodPolicy) Method() string { return p.method }

// Scope returns the permission scope checked before parameter decoding.
func (p MethodPolicy) Scope() string { return p.scope }

// Permission returns Scope as a bounded hostmodule.Permission.
func (p MethodPolicy) Permission() contract.Permission { return contract.Permission(p.scope) }

// Category returns the capability family of the method.
func (p MethodPolicy) Category() string { return p.category }

// NodeSafe reports whether the method belongs to the explicit closed NodeSafe set.
func (p MethodPolicy) NodeSafe() bool { return p.nodeSafe }

// LegacyKB reports whether the method is one of the 13 legacy KB node callbacks.
func (p MethodPolicy) LegacyKB() bool { return p.legacyKB }

// RequiresOptIn reports whether the method is gated behind the default-off v1 opt-in switch.
func (p MethodPolicy) RequiresOptIn() bool { return p.optInV1 }

// methodCatalog is the explicit closed policy table shared by hub and node admission.
// Hub-side methods never inherit NodeSafe; every NodeSafe entry must be declared here
// and matched by proto.PluginNodeSafeMethod.
var methodCatalog = buildMethodCatalog()

func buildMethodCatalog() map[string]MethodPolicy {
	entries := []MethodPolicy{
		// Legacy KB callbacks (13 methods): always enabled, wire and scopes unchanged.
		{method: assistantwire.MethodKBList, scope: extension.ScopeKBRead, category: CategoryKB, nodeSafe: true, legacyKB: true},
		{method: assistantwire.MethodKBGet, scope: extension.ScopeKBRead, category: CategoryKB, nodeSafe: true, legacyKB: true},
		{method: assistantwire.MethodKBDay, scope: extension.ScopeKBRead, category: CategoryKB, nodeSafe: true, legacyKB: true},
		{method: assistantwire.MethodKBSearch, scope: extension.ScopeKBRead, category: CategoryKB, nodeSafe: true, legacyKB: true},
		{method: assistantwire.MethodKBRecent, scope: extension.ScopeKBRead, category: CategoryKB, nodeSafe: true, legacyKB: true},
		{method: assistantwire.MethodKBOwner, scope: extension.ScopeKBRead, category: CategoryKB, nodeSafe: true, legacyKB: true},
		{method: assistantwire.MethodKBUpdate, scope: extension.ScopeKBWrite, category: CategoryKB, nodeSafe: true, legacyKB: true},
		{method: assistantwire.MethodKBPutRecording, scope: extension.ScopeKBWrite, category: CategoryKB, nodeSafe: true, legacyKB: true},
		{method: assistantwire.MethodKBPutDoc, scope: extension.ScopeKBWrite, category: CategoryKB, nodeSafe: true, legacyKB: true},
		{method: assistantwire.MethodKBPutSpeakerTurns, scope: extension.ScopeKBPutSpeakerTurns, category: CategoryKB, nodeSafe: true, legacyKB: true},
		{method: assistantwire.MethodKBReadRecordingAudio, scope: extension.ScopeKBReadRecordingAudio, category: CategoryKB, nodeSafe: true, legacyKB: true},
		{method: assistantwire.MethodKBAckRecordingAudio, scope: extension.ScopeKBAckRecordingAudio, category: CategoryKB, nodeSafe: true, legacyKB: true},
		{method: assistantwire.MethodKBRegenerateRecap, scope: extension.ScopeKBRegenerateRecap, category: CategoryKB, nodeSafe: true, legacyKB: true},

		// V1 migrated NodeSafe storage callbacks (strictly limited to get/list/transaction, off by default).
		{method: "storage.get", scope: ScopeStorage, category: CategoryStorage, nodeSafe: true, optInV1: true},
		{method: "storage.list", scope: ScopeStorage, category: CategoryStorage, nodeSafe: true, optInV1: true},
		{method: "storage.transaction", scope: ScopeStorage, category: CategoryStorage, nodeSafe: true, optInV1: true},

		// Non-v1 storage methods remain hub-only.
		{method: "storage.request", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},
		{method: "storage.queue.list", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},
		{method: "storage.queue.enqueue", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},
		{method: "storage.queue.claim", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},
		{method: "storage.queue.renew", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},
		{method: "storage.queue.ack", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},
		{method: "storage.queue.forget", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},
		{method: "storage.queue.retry", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},
		{method: "storage.blob.create", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},
		{method: "storage.blob.write", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},
		{method: "storage.blob.finish", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},
		{method: "storage.blob.delete", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},
		{method: "storage.blob.read", scope: ScopeStorage, category: CategoryStorage, nodeSafe: false},

		// Credential broker methods: never NodeSafe.
		{method: "secrets.get", scope: "secrets", category: CategorySecrets, nodeSafe: false},
		{method: "secrets.put", scope: "secrets", category: CategorySecrets, nodeSafe: false},
		{method: "secrets.delete", scope: "secrets", category: CategorySecrets, nodeSafe: false},
		{method: "secrets.list", scope: "secrets", category: CategorySecrets, nodeSafe: false},
		{method: "connector.secrets.get", scope: "secrets", category: CategorySecrets, nodeSafe: false},
		{method: "connector.secrets.put", scope: "secrets", category: CategorySecrets, nodeSafe: false},
		{method: "connector.secrets.delete", scope: "secrets", category: CategorySecrets, nodeSafe: false},
		{method: "connector.credentials.gh_token", scope: "secrets", category: CategorySecrets, nodeSafe: false},
		{method: "lark_tokens.tenant", scope: "secrets", category: CategorySecrets, nodeSafe: false},
		{method: "lark_tokens.user", scope: "secrets", category: CategorySecrets, nodeSafe: false},
		{method: "lark_tokens.endpoint", scope: "secrets", category: CategorySecrets, nodeSafe: false},

		// Other-machine and device-relay methods: never NodeSafe.
		{method: "nodes.call", scope: "machines", category: CategoryMachines, nodeSafe: false},
		{method: "machines.pair_link", scope: extension.ScopeMachinesPair, category: CategoryMachines, nodeSafe: false},
		{method: "machines.status", scope: extension.ScopeMachinesRead, category: CategoryMachines, nodeSafe: false},
		{method: "machines.usage_snapshot", scope: extension.ScopeMachineUsageRead, category: CategoryMachines, nodeSafe: false},
		{method: "browser.machines", scope: extension.ScopeBrowserRun, category: CategoryMachines, nodeSafe: false},
		{method: "browser.run", scope: extension.ScopeBrowserRun, category: CategoryMachines, nodeSafe: false},
		{method: "device.relay.devices", scope: "device.relay", category: CategoryMachines, nodeSafe: false},
		{method: "device.relay.call", scope: "device.relay", category: CategoryMachines, nodeSafe: false},
		{method: "device.relay.cancel", scope: "device.relay", category: CategoryMachines, nodeSafe: false},

		// Agent control, assistant, and host CLI methods: never NodeSafe.
		{method: "assistant.conversations", scope: extension.ScopeAssistantRead, category: CategoryAgent, nodeSafe: false},
		{method: "assistant.messages", scope: extension.ScopeAssistantRead, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodAssistantSessionPlaces, scope: extension.ScopeAssistantRead, category: CategoryAgent, nodeSafe: false},
		{method: "assistant.memory", scope: extension.ScopeAssistantMemoryRead, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodAssistantEntriesList, scope: extension.ScopeAssistantEntriesRead, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodAssistantEntriesWrite, scope: extension.ScopeAssistantEntriesWrite, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodAssistantEntriesWithdraw, scope: extension.ScopeAssistantEntriesWrite, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodAssistantRulebooksList, scope: extension.ScopeAssistantEntriesRead, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodAssistantMemoryDeliveriesList, scope: extension.ScopeAssistantMemoryRead, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodAssistantEvent, scope: extension.ScopeAssistantEvents, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodAssistantDataStatus, scope: "assistant.data", category: CategoryAgent, nodeSafe: false},
		{method: "model.complete", scope: extension.ScopeModels, category: CategoryAgent, nodeSafe: false},
		{method: "cli.call", scope: "host.cli", category: CategoryAgent, nodeSafe: false},
		{method: "review.run", scope: extension.ScopeReviewRun, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodActivityRead, scope: extension.ScopeActivityReadPrefix, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodStyleResolve, scope: extension.ScopeStyleRead, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodStyleCurrent, scope: extension.ScopeStyleRead, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodStylePropose, scope: extension.ScopeStyleWrite, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodStyleProposal, scope: extension.ScopeStyleRead, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodTranscriptionStart, scope: extension.ScopeTranscription, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodTranscriptionAudio, scope: extension.ScopeTranscription, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodTranscriptionFinish, scope: extension.ScopeTranscription, category: CategoryAgent, nodeSafe: false},
		{method: assistantwire.MethodTranscriptionCancel, scope: extension.ScopeTranscription, category: CategoryAgent, nodeSafe: false},

		// Cross-extension and manager-internal methods: never NodeSafe.
		{method: "extension.call", scope: extension.ScopeCallPrefix, category: CategoryCrossExtension, nodeSafe: false},
		{method: assistantwire.MethodKBExtensionUpdate, scope: extension.ScopeKBWrite, category: CategoryCrossExtension, nodeSafe: false},
		{method: assistantwire.MethodKBExtensionPutRecording, scope: extension.ScopeKBWrite, category: CategoryCrossExtension, nodeSafe: false},
		{method: assistantwire.MethodKBExtensionPutDoc, scope: extension.ScopeKBWrite, category: CategoryCrossExtension, nodeSafe: false},
		{method: assistantwire.MethodKBExtensionPutSpeakerTurns, scope: extension.ScopeKBPutSpeakerTurns, category: CategoryCrossExtension, nodeSafe: false},
		{method: assistantwire.MethodKBExtensionAckRecordingAudio, scope: extension.ScopeKBAckRecordingAudio, category: CategoryCrossExtension, nodeSafe: false},
		{method: assistantwire.MethodKBExtensionRegenerateRecap, scope: extension.ScopeKBRegenerateRecap, category: CategoryCrossExtension, nodeSafe: false},
		{method: "kb.forget", scope: extension.ScopeKBWrite, category: CategoryCrossExtension, nodeSafe: false},
		{method: "hub.context", scope: "hub.context", category: CategoryCrossExtension, nodeSafe: false},
		{method: "notify.compat", scope: extension.ScopeNotify, category: CategoryCrossExtension, nodeSafe: false},
		{method: "sent.record", scope: "sent.record", category: CategoryCrossExtension, nodeSafe: false},
		{method: "quota.http", scope: "quota.http", category: CategoryCrossExtension, nodeSafe: false},
		{method: "gateway.http", scope: "gateway.http", category: CategoryCrossExtension, nodeSafe: false},
		{method: "usage.http", scope: "usage.http", category: CategoryCrossExtension, nodeSafe: false},
		{method: "gateway.launchers", scope: "gateway", category: CategoryCrossExtension, nodeSafe: false},
		{method: "gateway.open", scope: "gateway", category: CategoryCrossExtension, nodeSafe: false},
		{method: "usage.gateway_accounts", scope: "usage", category: CategoryCrossExtension, nodeSafe: false},
	}
	out := make(map[string]MethodPolicy, len(entries))
	for _, entry := range entries {
		out[entry.method] = entry
	}
	return out
}

// Lookup returns the shared hub/node policy entry for method when known.
func Lookup(method string) (MethodPolicy, bool) {
	p, ok := methodCatalog[method]
	return p, ok
}

// LookupNodeSafe returns the policy only if method belongs to the closed NodeSafe
// set in both nodecallback and proto.
func LookupNodeSafe(method string) (MethodPolicy, bool) {
	p, ok := methodCatalog[method]
	if !ok || !p.nodeSafe || !proto.PluginNodeSafeMethod(method) {
		return MethodPolicy{}, false
	}
	return p, true
}

// AllowedOnNode reports whether method may be invoked through the node callback
// relay given the manager's storageOptIn toggle.
func AllowedOnNode(method string, storageOptIn bool) (MethodPolicy, bool) {
	p, ok := LookupNodeSafe(method)
	if !ok {
		return MethodPolicy{}, false
	}
	if p.legacyKB {
		if !proto.PluginNodeHubMethod(method) {
			return MethodPolicy{}, false
		}
		return p, true
	}
	if p.optInV1 && storageOptIn && proto.PluginNodeStorageMethod(method) {
		return p, true
	}
	return MethodPolicy{}, false
}

// LegacyKBMethods returns the sorted list of legacy KB callback methods.
func LegacyKBMethods() []string {
	var out []string
	for method, p := range methodCatalog {
		if p.nodeSafe && p.legacyKB {
			out = append(out, method)
		}
	}
	slices.Sort(out)
	return out
}

// OptInStorageMethods returns the sorted list of v1 opt-in NodeSafe storage methods.
func OptInStorageMethods() []string {
	var out []string
	for method, p := range methodCatalog {
		if p.nodeSafe && p.optInV1 {
			out = append(out, method)
		}
	}
	slices.Sort(out)
	return out
}

// NodeSafeMethods returns the sorted list of all closed NodeSafe callback methods.
func NodeSafeMethods() []string {
	var out []string
	for method, p := range methodCatalog {
		if p.nodeSafe {
			out = append(out, method)
		}
	}
	slices.Sort(out)
	return out
}

// HubOnlyMethods returns the sorted list of cataloged hub-only methods that are never NodeSafe.
func HubOnlyMethods() []string {
	var out []string
	for method, p := range methodCatalog {
		if !p.nodeSafe {
			out = append(out, method)
		}
	}
	slices.Sort(out)
	return out
}
