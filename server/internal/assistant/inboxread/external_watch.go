// Pure external-watch wake authorization predicates for the read model.
package inboxread

import (
	"time"

	w "github.com/nwverse/persona/server/internal/assistantwire"
)

// WakeLive reports whether a wake mark belongs to this machine and current occurrence.
func WakeLive(markMachine string, markWatchID w.ExternalWatchID, markedAt time.Time, machine string, now time.Time, futureTolerance, maxAge time.Duration) bool {
	if markWatchID == "" || (machine != "" && markMachine != "" && markMachine != machine) {
		return false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	delta := now.Sub(markedAt)
	return delta >= -futureTolerance && delta <= maxAge
}

// OwnerSubscribed reports whether a live wake resolves to its active standing watch or the exact completed one-shot occurrence.
func OwnerSubscribed(watch w.ExternalWatch, exists bool, wakeID w.ExternalWatchID, triggeredAt time.Time) bool {
	if !exists || wakeID == "" || watch.ID != wakeID || watch.OnMatch != w.ExternalWatchActionWake {
		return false
	}
	if !watch.OneShot && watch.Status == w.ExternalWatchActive {
		return true
	}
	if !watch.OneShot || watch.Status != w.ExternalWatchCompleted || triggeredAt.IsZero() || watch.LastTriggeredAt.IsZero() {
		return false
	}
	marked := triggeredAt.UTC().Truncate(time.Microsecond)
	claimed := watch.LastTriggeredAt.UTC().Truncate(time.Microsecond)
	return marked.Equal(claimed)
}
