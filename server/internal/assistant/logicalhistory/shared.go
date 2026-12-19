package logicalhistory

import (
	"context"
	"crypto/rand"
	"encoding/hex"

	"github.com/nwverse/persona/server/internal/assistant/histguard"
	"github.com/nwverse/persona/server/internal/i18n"
)

// What logical history uses of the root package's small helpers, here so it does not reach back for them. Each is a
// copy of the root's (named after it), which keeps its own.

// errNoSuchConversation is the 404 to an extension's token for a conversation it is not shown (the root's
// feed_wire.go).
var errNoSuchConversation = i18n.Err("hub-deleted_sessions.unknown")

// roleExtension is an extension's token in the request's role header (the root's handler.go).
const roleExtension = "extension"

// randomHex is n random bytes in hex (the root's service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// intValue is *p, or zero for nil (the root's durablehistory_wire.go).
func intValue(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// historyPageMeta separates coverage/staleness partiality from per-item payload truncation on internal durable
// history reads without changing the wire semantics of a page's Partial (the root's durablehistory_wire.go, whose
// fields files of the to-do, task and supervise lane read).
type historyPageMeta struct {
	observed          bool
	coveragePartial   bool
	payloadIncomplete bool
}

// withHistoryPageMeta is ctx with meta filled in by the durable history read it is handed to (the root's
// durablehistory_wire.go).
func withHistoryPageMeta(ctx context.Context, meta *historyPageMeta) context.Context {
	return histguard.WithPageMeta(ctx, func(coveragePartial, payloadIncomplete bool) {
		if meta != nil {
			meta.observed, meta.coveragePartial, meta.payloadIncomplete = true, coveragePartial, payloadIncomplete
		}
	})
}
