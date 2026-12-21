package proto

import "github.com/nwverse/persona/server/internal/nodeproto"

// The hub can queue in-place model changes on nodes that announce the same capability.
func init() { Features = append(Features, nodeproto.ModelQueue) }
