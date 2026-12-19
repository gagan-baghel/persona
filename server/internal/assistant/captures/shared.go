package captures

import (
	"crypto/rand"
	"encoding/hex"
)

// What quick capture uses of the root package's small helpers, here so it does not reach back for them. Each is a copy
// of the root's (named after it), which keeps its own.

// randomHex is n random bytes in hex, for a capture's id (the root's service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
