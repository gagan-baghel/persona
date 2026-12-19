package healthtell

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// What Tell Health uses of the root package's small helpers, here so it does not reach back for them. Each is a copy
// of the root's (named after it), which keeps its own.

// captureClientID is a device's id for one sentence: what an offline device sends again with each retry (the
// captures package's captures.go, where it is a capture's).
var captureClientID = lazyre.New(`^[A-Za-z0-9._:-]{8,128}$`)

// randomHex is n random bytes in hex (the root's service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// newGuestSessionID is the id the manager registers before asking the node to start (the root's guest.go).
func newGuestSessionID() string {
	id := randomHex(16)
	return fmt.Sprintf("%s-%s-%s-%s-%s", id[:8], id[8:12], id[12:16], id[16:20], id[20:])
}
