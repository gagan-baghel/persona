package sharedresources

import (
	"crypto/rand"
	"encoding/hex"
)

// What the shared resources use of the root package's small helpers, here so they do not reach back for them. Each is
// a copy of the root's (named after it), which keeps its own.

// randomHex is n random bytes in hex, for a lease's id and an external ticket's lease id (the root's service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
