package proto

import "github.com/nwverse/persona/server/internal/nodeproto"

// The hub serves POST /api/v1/sessions/{mid}/{sid}/clear: start an empty conversation in the same Agent terminal
// (#22891). It shares its name with the node's own announcement of the same ability.
func init() { Features = append(Features, nodeproto.SessionClear) }
