package proto

import "github.com/nwverse/persona/server/internal/nodeproto"

// FeatureCodexReadOnlyNetwork advertises support for capability-gated Codex
// read-only networking (readOnly sandbox with networkAccess enabled and
// approval policy "never"). Nodes announce the same capability in node.info;
// nodes that omit it retain conservative compatibility behavior.
const FeatureCodexReadOnlyNetwork = nodeproto.CodexReadOnlyNetwork

func init() { Features = append(Features, FeatureCodexReadOnlyNetwork) }
