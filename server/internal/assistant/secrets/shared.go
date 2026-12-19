package secrets

import (
	"crypto/rand"
	"encoding/hex"
	"math"
	"time"
)

// What the two cards use of the root package's small helpers, here so they do not reach back for them. Each is a copy
// of the root's (named after it), which keeps its own.

// redactedValue stands for what was typed into a secret field wherever the answer is kept or told (the root's
// fleet_ix.go): a replay of the password card's answer only ever has it.
const redactedValue = "<redacted>"

// randomHex is n random bytes in hex (the root's service.go).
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
