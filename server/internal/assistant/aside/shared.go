package aside

import (
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

// What the side chats used of the root package's small helpers, here so they do not reach back for it. It is a copy of
// the root's (named after it), which keeps its own.

// spaceOf is the space of an assistant conversation: its own Space when the hub set it, else its directory's (the
// root's health.go).
func spaceOf(c proto.Session) string {
	if c.Space != "" {
		return c.Space
	}
	return identity.SpaceOf(c.Cwd)
}
