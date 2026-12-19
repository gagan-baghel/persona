package nodeproto

// SessionHost announces that every running session on the node belongs to an
// independent SessionHost process outliving the node, and that node updates
// hand over all sessions atomically under the persona.handover/v2 contract
// (server/internal/sessionhost) without waiting for idle, reporting handover
// counts, generation and manifest digests in node.info.handover.
//
// It is never in Announced: a node adds it only while it hands its sessions
// over at an update's exit (node.Node.capabilities, with node_hot_update_v1),
// since a node announcing it without handing over would have every deployment
// refused for a missing handover report. Older nodes and nodes without the
// handover omit it and keep the legacy deploy path (devices/deploy_legacy.go).
const SessionHost = "session_host_v1"
