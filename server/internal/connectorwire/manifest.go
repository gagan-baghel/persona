package connectorwire

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"time"
)

// Capability is something a connector declares it does (Manifest.Capabilities). The hub's pipes go by the
// declaration: a capability's interface is looked for (As) only when the manifest declares it.
type Capability string

// Capabilities and the interface each stands for. The names are the ones GET /api/v1/connectors lists (except
// CapSettle, CapGroup, CapMeta, CapFallback and CapRecall, which only the hub uses). CapFallback is a promise, not an
// interface: every inbox thing carries a fallback tier (ThingExtra.RuleTier), so its items never need the model to come in
// (docs/extensions/extensions.md). CapRecall is a declaration with no interface to check: a program's connector says it
// can take back what it sent (connector.recall), and the hub offers it a recall only then (RecallerOf); a built-in
// connector that can recall just implements Recaller.
const (
	CapStatus   Capability = "status"   // Accounts
	CapTools    Capability = "tools"    // ReadTools
	CapCatalog  Capability = "catalog"  // Catalog
	CapActions  Capability = "actions"  // Actions
	CapEvents   Capability = "events"   // Events
	CapInbox    Capability = "inbox"    // Inbox
	CapSettle   Capability = "settle"   // InboxSettler
	CapArchive  Capability = "archive"  // Archive
	CapChats    Capability = "chats"    // Chats
	CapItems    Capability = "items"    // Items
	CapLogin    Capability = "login"    // Login
	CapOptions  Capability = "options"  // Options
	CapThreads  Capability = "threads"  // Threads
	CapSnapshot Capability = "snapshot" // Snapshot
	CapGroup    Capability = "group"    // Grouper
	CapMeta     Capability = "meta"     // EventWriter (with CapGroup and MetaDescription)
	CapFallback Capability = "fallback" // (none: every inbox thing carries extra.rule_tier)
	CapMachines Capability = "machines" // Machines
	CapRecall   Capability = "recall"   // (none: a program's connector declares it; Recaller is found by RecallerOf)
	// CapInboxVisibility is a promise that the provider enforces initialize.inbox_visibility before returning source
	// content, including a positive group-type preflight for the all-direct-chats switch. A declaring provider may still
	// refuse global reads; when it returns them as normalized message/chat rows, the manager independently filters them
	// again before model delivery (docs/assistant/inbox.md). Older providers do not declare it, so reads they cannot
	// authorize remain refused.
	CapInboxVisibility Capability = "inbox_visibility" // (none)
	// History import (docs/protocol/connector-protocol.md "History"): CapHistory needs CapArchive, CapHistoryAnchors
	// needs CapHistory, and CapHistoryLocalAnchors needs CapHistoryAnchors.
	CapHistory             Capability = "history"               // History
	CapHistoryAnchors      Capability = "history_anchors"       // HistoryAnchorsReader
	CapHistoryLocalAnchors Capability = "history_local_anchors" // (none: promises fill="local" local-only anchor seed over history.anchors)
	// CapOutboundSend declares that a connector participates in owner-approved outbound sends
	// (connector.outbound.prepare + connector.outbound.send).
	CapOutboundSend Capability = "outbound_send" // OutboundSender
)

// Manifest is what a connector says it is and does, in one place (docs/extensions/connectors.md "Capability declarations: one explicit manifest"): read whenever the
// hub needs it, so it answers from memory. A program's (connector/proc) is what the program said when it started.
type Manifest struct {
	Capabilities []Capability
	// Hosts are the web hosts its links live on (github.com, or an Enterprise host only the config knows): the app
	// uses them for the link card's icon and "Open in GitHub".
	Hosts []string
	// AgentTools are the tools (patterns, path.Match: "mail_*") the coding agents get too, not only the assistant.
	AgentTools []string
	// Unlisted are the tools (patterns, path.Match) left out of the models' tool lists: a front end of the
	// connector's own calls them by name (Telegram's tg CLI and its skill). It is not a permission: called by name,
	// one runs like any other (an action through the gate), and an agent only gets those AgentTools gives it.
	Unlisted []string
	// ConfirmAlways are the actions (patterns, path.Match: "example_send") the gate never lets a rule allow: whatever
	// connector_gate says, the user confirms them on the phone (Decide). A deny rule still denies. It is a floor the
	// connector sets for its writes, not a permission: the user's own sends (Registry.Run) are not gated at all.
	ConfirmAlways []string
	// WritePolicies are what the connector promises about some of its write actions, one entry per exact action
	// (WritePolicy). They only ever let the gate ask less under the hub's own checks (connector.gate): a
	// connector_gate rule, ConfirmAlways, a conversation that confirms each write and the outbound privacy review still
	// win, and the hub refuses a policy for an action whose name reads as sending, paying, deleting or touching
	// credentials (CheckWritePolicies).
	WritePolicies []WritePolicy
	// VisibleWrites declares visible-write audience, format, and prose field paths for exact write actions.
	VisibleWrites []VisibleWritePolicy
	// HandlePrefixes registers connector-specific opaque handle prefixes (for example "usr_" or "ch_") observed when
	// leaked into human-visible writes.
	HandlePrefixes []string
	// Autolinks registers destination-platform autolink prefixes (for example "#" or "!") exempted from bare-reference
	// observations.
	Autolinks []string
	// Poll is how often the hub asks Archive for changes; 0 is the hub's default.
	Poll time.Duration
	// InboxSwitch: it brings things into the Inbox through a path of the manager's own, not Collect (mail, #5307), and
	// has the Add to Inbox switch (FeedInbox) all the same; without CapInbox it answers no inbox round itself.
	InboxSwitch bool
	// Kinds are the kinds its inbox things have (InboxThing.Kind): prompts/inbox/kinds/<id>.md tells the models what
	// each means. A thing of a kind not here is still taken, and logged.
	Kinds []string
	// ArchiveSources are other names its archive may file conversations under (ChatBatch.Source), besides its id:
	// one kind of conversation kept apart from the rest (a feed's posts the user is in, besides the chats), or ids
	// the knowledge base had before a connector moved (docs/protocol/connector-protocol.md "Knowledge base"). Same pattern as an id.
	ArchiveSources []string
	// HistoryPageLimit caps archive.history reads. Zero leaves sizing to the profile.
	HistoryPageLimit int
	// HistoryFill is the read mode its history import currently uses, when it reports one. It is runtime
	// information rather than a capability: the hub passes it to the knowledge base so a change can release
	// conversations deferred under an earlier mode. Empty: the source reports no mode.
	HistoryFill string
	// MetaDescription says what its events' meta is, for the model that relates new messages to them: required with
	// CapMeta, refused without it.
	MetaDescription string
	// CLI is the command on the assistant's PATH that is this connector's command line (Telegram's tg): the node
	// writes it to run `personad tool --cli <id>`, which has the connector's <id>_cli tool read each command line and
	// calls the tool it names, through the gate (docs/protocol/connector-protocol.md "Command line"). Empty: none.
	CLI string
	// Proxy: it answers for a program or a machine (connector/proc), so it implements every interface and has only
	// what it declares. Check holds the others to "declared exactly what it implements".
	Proxy bool
}

// Has says whether the manifest declares cp.
func (m Manifest) Has(cp Capability) bool { return slices.Contains(m.Capabilities, cp) }

// ForAgents says whether the coding agents get the tool name too.
func (m Manifest) ForAgents(name string) bool {
	return slices.ContainsFunc(m.AgentTools, matching(name))
}

// Listed says whether the tool name goes in the models' tool lists (Unlisted).
func (m Manifest) Listed(name string) bool { return !slices.ContainsFunc(m.Unlisted, matching(name)) }

// AlwaysConfirms says whether the action name is one the gate always has the user confirm (ConfirmAlways).
func (m Manifest) AlwaysConfirms(name string) bool {
	return slices.ContainsFunc(m.ConfirmAlways, matching(name))
}

// WritePolicyFor is the write policy declared for the exact action name, if there is one.
func (m Manifest) WritePolicyFor(name string) (WritePolicy, bool) {
	for _, p := range m.WritePolicies {
		if p.Action == name {
			return p, true
		}
	}
	return WritePolicy{}, false
}

// VisibleWritePolicyFor is the visible-write policy declared for the exact action name, if there is one.
func (m Manifest) VisibleWritePolicyFor(name string) (VisibleWritePolicy, bool) {
	for _, p := range m.VisibleWrites {
		if p.Action == name {
			return p, true
		}
	}
	return VisibleWritePolicy{}, false
}

// matching is whether a pattern (path.Match) matches name.
func matching(name string) func(string) bool {
	return func(p string) bool { ok, err := path.Match(p, name); return err == nil && ok }
}

// CheckKinds holds a connector's inbox kinds to what tells the models about them (prompts/inbox/kinds/<id>.md):
// describe renders the description of a kind. Each declared kind must read differently from the others, so at most
// one reads as the template's fallback (its else) and a kind the template does not know shows up as a twin of it.
func CheckKinds(kinds []string, describe func(kind string) string) error {
	seen := map[string]string{}
	var errs []error
	for _, k := range kinds {
		d := describe(k)
		if other, ok := seen[d]; ok {
			errs = append(errs, fmt.Errorf("kinds %q and %q read the same: %q", other, k, d))
		}
		seen[d] = k
	}
	return errors.Join(errs...)
}
