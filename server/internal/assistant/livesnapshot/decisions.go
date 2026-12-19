package livesnapshot

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// RecentDecision bounds snapshot recall without changing the ledger. An unlinked card has no task closure
// to retire it, so keep it for one day. Open work retains the usual window and explicit rules keep their expiry.
func RecentDecision(e proto.AssistantEntry, openTask bool, now time.Time) bool {
	if !e.ExpiresAt.IsZero() && !e.ExpiresAt.After(now) {
		return false
	}
	for _, tag := range e.Tag {
		t := strings.ToLower(strings.TrimSpace(tag))
		if t == "standing" || t == "global" || t == "permanent" || strings.HasPrefix(t, proto.RulebookTagPrefix) {
			return true
		}
	}
	if e.Source.Card != "" && !openTask {
		return e.At.After(now.Add(-24 * time.Hour))
	}
	return e.At.IsZero() || !e.At.Before(now.Add(-14*24*time.Hour))
}
