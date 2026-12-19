package topics

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// What the topics used of the root package's small helpers, here so they do not reach back for them. Each is a copy
// of the root's (named after it), which keeps its own.

// randomHex is n random bytes in hex, for a new topic's id and a logical conversation's adopted id (the root's
// service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var sessionIDRe = lazyre.New(`^[A-Za-z0-9._-]{1,128}$`)

// validSessionID: id is a session id a request may name (the root's conversations.go).
func validSessionID(id string) bool { return sessionIDRe.MatchString(id) }
