package secretfill

import (
	"crypto/rand"
	"encoding/hex"
	"math"
	"time"
)

// What the fill uses of the root package's small helpers, here so it does not reach back for them. Each is a copy of
// the root's (named after it), which keeps its own.

// randomHex is n random bytes in hex, for the fill card's id (the root's service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// secondsCeil is d in whole seconds, rounded up; 0 for none (the root's owner_card_expiry.go).
func secondsCeil(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return max(1, int(math.Ceil(d.Seconds())))
}
