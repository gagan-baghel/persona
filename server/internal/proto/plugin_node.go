package proto

import "encoding/json"

// Plugins' programs on computers (docs/plans/plan-extensions.md"7", #1830): what the hub and a node say to each other
// about them (extmgr/extension_nodes.go, node/plugins.go). The hub keeps what should run where; the node does it.

// PluginNodeExtensionID is the public extension identifier carried in hub/node plugin program wire messages.
type PluginNodeExtensionID string

// String returns the raw extension identifier.
func (id PluginNodeExtensionID) String() string { return string(id) }

// PluginNodeStorageID is the durable installation storage slot identifier on a node.
type PluginNodeStorageID string

// String returns the raw storage slot identifier.
func (id PluginNodeStorageID) String() string { return string(id) }

// PluginNodeUploadID is the identifier of an in-flight plugin package upload to a node.
type PluginNodeUploadID string

// String returns the raw upload identifier.
func (id PluginNodeUploadID) String() string { return string(id) }

// PluginNodeInitPayload is the opaque JSON initialize payload delivered to a computer's plugin program.
type PluginNodeInitPayload json.RawMessage

// MarshalJSON writes the initialize payload as raw JSON (null when empty).
func (p PluginNodeInitPayload) MarshalJSON() ([]byte, error) {
	return json.RawMessage(p).MarshalJSON()
}

// UnmarshalJSON keeps a copy of the initialize payload as raw JSON.
func (p *PluginNodeInitPayload) UnmarshalJSON(data []byte) error {
	return (*json.RawMessage)(p).UnmarshalJSON(data)
}

// PluginNodeCallParams is the opaque JSON parameters of a plugin.node.call request to a computer's plugin program.
type PluginNodeCallParams json.RawMessage

// MarshalJSON writes the params as raw JSON (null when empty).
func (p PluginNodeCallParams) MarshalJSON() ([]byte, error) {
	return json.RawMessage(p).MarshalJSON()
}

// UnmarshalJSON keeps a copy of the params as raw JSON.
func (p *PluginNodeCallParams) UnmarshalJSON(data []byte) error {
	return (*json.RawMessage)(p).UnmarshalJSON(data)
}

// PluginNodeEventParams is the opaque JSON parameters of a plugin.node.event notification from a computer's plugin program.
type PluginNodeEventParams json.RawMessage

// MarshalJSON writes the params as raw JSON (null when empty).
func (p PluginNodeEventParams) MarshalJSON() ([]byte, error) {
	return json.RawMessage(p).MarshalJSON()
}

// UnmarshalJSON keeps a copy of the params as raw JSON.
func (p *PluginNodeEventParams) UnmarshalJSON(data []byte) error {
	return (*json.RawMessage)(p).UnmarshalJSON(data)
}

// PluginNodeProgram is one plugin version that should be on a machine: Digest is the sha256 of the package the hub
// sends it (a tar.gz of the installed package, with that platform's program only).
type PluginNodeProgram struct {
	StorageID PluginNodeStorageID   `json:"storage_id,omitempty"`
	Revision  int64                 `json:"identity_revision,omitempty"`
	ID        PluginNodeExtensionID `json:"id"`
	Version   string                `json:"version"`
	Digest    string                `json:"digest"`
}

// PluginNodeIdentity binds a public identity to one durable installation slot.
// Revision is the committed installation's updated_at in Unix nanoseconds.
type PluginNodeIdentity struct {
	// InstalledAt distinguishes an explicit fresh installation from an identity upgrade.
	InstalledAt int64 `json:"installed_at,omitempty"`
	// Retired is reply-only: a tombstone preventing delayed operations from reopening a removed slot.
	Retired   bool                  `json:"retired,omitempty"`
	ID        PluginNodeExtensionID `json:"id"`
	StorageID PluginNodeStorageID   `json:"storage_id"`
	Revision  int64                 `json:"revision"`
}

// PluginNodeIdentityRequest is also the authenticated capability probe when Slots is empty.
type PluginNodeIdentityRequest struct {
	Slots []PluginNodeIdentity `json:"slots,omitempty"`
}

type PluginNodeIdentityReply struct {
	Revision  int64                `json:"revision,omitempty"`
	Slots     []PluginNodeIdentity `json:"slots,omitempty"`
	Supported bool                 `json:"supported"`
}

func (p PluginNodeProgram) StorageKey() string {
	if p.StorageID != "" {
		return p.StorageID.String()
	}
	return p.ID.String()
}

func (p PluginNodeStart) StorageKey() string {
	if p.StorageID != "" {
		return p.StorageID.String()
	}
	return p.ID.String()
}

// PluginNodeHave: plugin.node.have, whether the node has that package (and its digest matches).
type PluginNodeHave struct {
	Have bool `json:"have"`
}

// PluginNodePutBegin: plugin.node.put.begin, a package on its way in chunks (plugin.node.put.chunk, …commit).
type PluginNodePutBegin struct {
	PluginNodeProgram
	Size int64 `json:"size"`
}

// PluginNodePutChunk: one chunk, at its offset.
type PluginNodePutChunk struct {
	UploadID PluginNodeUploadID `json:"upload_id"`
	Offset   int64              `json:"offset"`
	Data     []byte             `json:"data"`
}

// PluginNodeStart: plugin.node.start, run (or keep running) that version of the plugin's program. Init is the
// initialize the program gets (configuration and the secrets its computers get: kept in memory only).
type PluginNodeStart struct {
	StorageID PluginNodeStorageID   `json:"storage_id,omitempty"`
	Revision  int64                 `json:"identity_revision,omitempty"`
	ID        PluginNodeExtensionID `json:"id"`
	Name      string                `json:"name"`
	Version   string                `json:"version"`
	Command   string                `json:"command"` // inside the package
	Args      []string              `json:"args,omitempty"`
	Env       map[string]string     `json:"env,omitempty"`
	RPC       bool                  `json:"rpc"`
	HTTP      bool                  `json:"http,omitempty"`
	// AgentRuntimes asks the node to expose a private runtime.sock relay to this
	// program (node.permissions.agent_runtimes): the node creates the 0600 relay
	// socket, injects PERSONA_RUNTIME_SOCKET and signs a run relay ticket.
	AgentRuntimes bool `json:"agent_runtimes,omitempty"`
	// Keep: "lease" (stopped once Lease runs out without a renewal) or "always".
	Keep         string                `json:"keep"`
	LeaseSeconds int                   `json:"lease_seconds,omitempty"`
	Init         PluginNodeInitPayload `json:"init"`
	// CallbackMethods lists optional non-legacy NodeSafe hub methods enabled for this run.
	// Empty by default so legacy KB-only behavior and wire JSON remain unchanged.
	CallbackMethods []string `json:"callback_methods,omitempty"`
}

// PluginNodeSync: plugin.node.sync, everything that should run on the machine; the node stops the rest and removes
// their packages, and the data of plugins no longer installed at all (not in Installed).
type PluginNodeSync struct {
	// Revision fences even an empty uninstall snapshot against a newer installed run.
	Revision       int64                `json:"revision,omitempty"`
	Identity       bool                 `json:"identity,omitempty"`
	InstalledSlots []PluginNodeIdentity `json:"installed_slots,omitempty"`
	Programs       []PluginNodeProgram  `json:"programs"`
	Installed      []string             `json:"installed"`
}

// PluginNodeState is how a plugin's program is on a machine: State is host's (running, starting, stopped, error…),
// or "missing" (no package of that version), "lease_expired" (the hub did not renew it in time).
type PluginNodeState struct {
	Revision int64                 `json:"identity_revision,omitempty"`
	ID       PluginNodeExtensionID `json:"id"`
	Version  string                `json:"version"`
	State    string                `json:"state"`
	Error    string                `json:"error,omitempty"`
}

// PluginNodeStates: what plugin.node.sync and plugin.node.status answer.
type PluginNodeStates struct {
	Programs []PluginNodeState `json:"programs"`
}

// CodeExtensionUpdateRequired says that the Hub and the extension program on a computer do not run the same package
// revision, or that the program is too old to know the requested method. The owner updates the extension (or waits for
// an upgrade to reach the computer) and retries; falling back to an older quiet path is never a valid answer.
const CodeExtensionUpdateRequired = "extension_update_required"

// PluginNodeCall: plugin.node.call, a method of the plugin protocol to the program.
type PluginNodeCall struct {
	ID     PluginNodeExtensionID `json:"id"`
	Method string                `json:"method"`
	Params PluginNodeCallParams  `json:"params,omitempty"`
	// Version and Revision are set for calls whose Hub-side caller requires the exact package release it negotiated
	// (currently op.authorize). A node that knows these fields refuses a stale running program instead of letting it
	// answer with older behavior. Older nodes ignore them, and ordinary calls leave them empty.
	Version  string `json:"version,omitempty"`
	Revision int64  `json:"identity_revision,omitempty"`
}

// ProgramMatches reports whether the running program's version and identity revision satisfy this call's optional
// fence. Empty expected fields impose no requirement, so ordinary calls and older Hubs keep their old behavior.
func (c PluginNodeCall) ProgramMatches(version string, revision int64) bool {
	if c.Version != "" && c.Version != version {
		return false
	}
	if c.Revision != 0 && c.Revision != revision {
		return false
	}
	return true
}

// PluginNodeRenew: plugin.node.renew, the hub is still there: the programs it keeps on a lease go on.
type PluginNodeRenew struct {
	IDs          []PluginNodeExtensionID `json:"ids"`
	LeaseSeconds int                     `json:"lease_seconds"`
}

// PluginNodeEvent is the event plugin.node.event: something a program said (event), for the hub to pass on.
type PluginNodeEvent struct {
	Revision int64                 `json:"identity_revision,omitempty"`
	ID       PluginNodeExtensionID `json:"id"`
	Event    string                `json:"event"`
	Params   PluginNodeEventParams `json:"params,omitempty"`
}

// MethodPluginNodeHubCall is a node's request plugin.node.hub_call: a program on that computer calls one of the hub's
// methods for extensions (docs/extensions/extensions.md "Programs running on computers"). The manager answers only
// the methods on its allowlist, with the extension's own granted scopes, as for its program on the hub; an older hub
// answers that it does not know the method.
const MethodPluginNodeHubCall = "plugin.node.hub_call"

// PluginNodeHubCallParams is the opaque JSON parameters of a hub call relayed from a computer's plugin program.
type PluginNodeHubCallParams json.RawMessage

// MarshalJSON writes the params as raw JSON (null when empty).
func (p PluginNodeHubCallParams) MarshalJSON() ([]byte, error) {
	return json.RawMessage(p).MarshalJSON()
}

// UnmarshalJSON keeps a copy of the params as raw JSON.
func (p *PluginNodeHubCallParams) UnmarshalJSON(data []byte) error {
	return (*json.RawMessage)(p).UnmarshalJSON(data)
}

// PluginNodeHubCall is plugin.node.hub_call's params: which extension's program (its id and identity revision, as the
// node started it), the method and its params. The machine is the connection the request came in on, never a field.
// Run is populated by the node host only for non-legacy callbacks and omitted on legacy KB calls.
type PluginNodeHubCall struct {
	Revision int64                   `json:"identity_revision,omitempty"`
	ID       PluginNodeExtensionID   `json:"id"`
	Method   string                  `json:"method"`
	Params   PluginNodeHubCallParams `json:"params,omitempty"`
	Run      string                  `json:"run,omitempty"`
}

// PluginNodeHubMethod: method is one a program on a computer may call on the hub (plugin.node.hub_call). The node
// forwards only these by default and answers unknown_method for the rest itself; the manager checks again, then the
// extension's scopes as for its program on the hub. Knowledge-base calls only: none of them reaches another computer,
// a secret, the hub's token or an agent.
func PluginNodeHubMethod(method string) bool {
	switch method {
	case "kb.list", "kb.get", "kb.day", "kb.search", "kb.recent", "kb.owner", "kb.update", "kb.put_recording", "kb.put_doc",
		"kb.put_speaker_turns", "kb.read_recording_audio", "kb.ack_recording_audio", "kb.regenerate_recap":
		return true
	}
	return false
}

// PluginNodeStorageMethod reports whether method belongs to the v1 closed NodeSafe storage callback set.
func PluginNodeStorageMethod(method string) bool {
	switch method {
	case "storage.get", "storage.list", "storage.transaction":
		return true
	}
	return false
}

// PluginNodeSafeMethod reports whether method belongs to the explicit closed NodeSafe callback set
// (legacy KB callbacks plus v1 approved storage callbacks). Credential broker, cross-extension,
// other-machine, and agent-control methods are never NodeSafe.
func PluginNodeSafeMethod(method string) bool {
	return PluginNodeHubMethod(method) || PluginNodeStorageMethod(method)
}

// PluginNodeRelayAllowed reports whether a node may relay method given its start spec's opted-in
// CallbackMethods. Legacy KB methods are always relayed; non-legacy methods require both membership
// in the closed NodeSafe set and explicit opt-in in allowed.
func PluginNodeRelayAllowed(method string, allowed []string) bool {
	if PluginNodeHubMethod(method) {
		return true
	}
	if !PluginNodeSafeMethod(method) {
		return false
	}
	for _, name := range allowed {
		if name == method {
			return true
		}
	}
	return false
}

// NewPluginNodeHubCall builds a hub callback request for a node-hosted program.
// Legacy KB callbacks omit Run so their wire payload stays byte-for-byte unchanged.
// Non-legacy NodeSafe callbacks require a non-empty hostRun and return ok=false otherwise.
func NewPluginNodeHubCall(id PluginNodeExtensionID, revision int64, method string, params json.RawMessage, hostRun string) (PluginNodeHubCall, bool) {
	req := PluginNodeHubCall{ID: id, Revision: revision, Method: method, Params: PluginNodeHubCallParams(params)}
	if !PluginNodeHubMethod(method) {
		if hostRun == "" {
			return PluginNodeHubCall{}, false
		}
		req.Run = hostRun
	}
	return req, true
}
