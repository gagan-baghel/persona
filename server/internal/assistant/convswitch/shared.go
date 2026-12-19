package convswitch

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// What the switch book used of the root package's small helpers, here so it does not reach back for them. Each is a
// copy of the root's (named after it), which keeps its own.

// randomHex is n random bytes in hex (the root's service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// outboundNotDone is what a tool tells the model when its card did not let it go (outcome: how the card ended):
// declined only when the user themselves declined it on a device, otherwise nobody answered it; nothing says what
// did not happen (the root's health.go).
func outboundNotDone(outcome, declined, nothing string) string {
	if outcome == proto.OutcomeDeclined {
		return declined
	}
	return prompts.RenderOutboundUnanswered(prompts.OutboundUnanswered{Outcome: outcome, Nothing: nothing})
}
