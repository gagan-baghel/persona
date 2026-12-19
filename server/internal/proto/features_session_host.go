package proto

import "github.com/nwverse/persona/server/internal/nodeproto"

// FeatureSessionHost advertises hub and manager support for capability-gated
// SessionHost hot handover (session_host_v1): verifying node.info.handover
// counts, generation and digest before confirming an update, and bounding
// session.send queueing across the node switching window. Nodes that omit
// session_host_v1 retain the legacy deploy path.
const FeatureSessionHost = nodeproto.SessionHost

func init() { Features = append(Features, FeatureSessionHost) }
