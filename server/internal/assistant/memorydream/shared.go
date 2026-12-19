package memorydream

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// What the memory dreaming used of the root package's small helpers, here so it does not reach back for them. Each
// is a copy of the root's (named after it), which keeps its own.

// randomHex is n random bytes in hex, for a run's operation id and a proposal's id (the root's service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var sessionIDRe = lazyre.New(`^[A-Za-z0-9._-]{1,128}$`)

// validSessionID: id is a session id a request may name (the root's conversations.go).
func validSessionID(id string) bool { return sessionIDRe.MatchString(id) }

// spaceOf is the space of an assistant conversation: its own Space when the hub set it, else its directory's (the
// root's health.go).
func spaceOf(c proto.Session) string {
	if c.Space != "" {
		return c.Space
	}
	return identity.SpaceOf(c.Cwd)
}

// runSpace is the space session c works in for hiding and confirming: its own Space or its directory's, a directory
// inside a space counting as the space (identity.SpaceAt: this only hides, so a subfolder counts; the root's
// health.go).
func runSpace(c proto.Session) string {
	if sp := spaceOf(c); sp != "" {
		return sp
	}
	return identity.SpaceAt(c.Cwd)
}
