package inboxread

import (
	"testing"
	"time"

	w "github.com/nwverse/persona/server/internal/assistantwire"
)

func TestWakeLive(t *testing.T) {
	now := time.Now().UTC()
	const tolerance = 2 * time.Minute
	const maxAge = 30 * time.Minute
	tests := []struct {
		name        string
		markMachine string
		watchID     w.ExternalWatchID
		markedAt    time.Time
		machine     string
		at          time.Time
		want        bool
	}{
		{name: "current wake", markMachine: "server", watchID: "watch-1", markedAt: now, machine: "server", at: now, want: true},
		{name: "empty watch", markMachine: "server", markedAt: now, machine: "server", at: now},
		{name: "different machine", markMachine: "laptop", watchID: "watch-1", markedAt: now, machine: "server", at: now},
		{name: "expired", markMachine: "server", watchID: "watch-1", markedAt: now, machine: "server", at: now.Add(maxAge + time.Second)},
		{name: "too far in future", markMachine: "server", watchID: "watch-1", markedAt: now, machine: "server", at: now.Add(-tolerance - time.Second)},
		{name: "small clock skew", markMachine: "server", watchID: "watch-1", markedAt: now, machine: "server", at: now.Add(-tolerance), want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := WakeLive(tc.markMachine, tc.watchID, tc.markedAt, tc.machine, tc.at, tolerance, maxAge); got != tc.want {
				t.Fatalf("WakeLive() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestOwnerSubscribed(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 123456789, time.UTC)
	active := w.ExternalWatch{ID: "watch-1", Status: w.ExternalWatchActive, OnMatch: w.ExternalWatchActionWake}
	completed := w.ExternalWatch{
		ID: active.ID, Status: w.ExternalWatchCompleted, OnMatch: w.ExternalWatchActionWake,
		OneShot: true, LastTriggeredAt: now.Truncate(time.Microsecond),
	}
	tests := []struct {
		name        string
		watch       w.ExternalWatch
		exists      bool
		wakeID      w.ExternalWatchID
		triggeredAt time.Time
		want        bool
	}{
		{name: "active standing watch", watch: active, exists: true, wakeID: active.ID, want: true},
		{name: "active one-shot is not standing", watch: w.ExternalWatch{ID: active.ID, Status: w.ExternalWatchActive, OnMatch: w.ExternalWatchActionWake, OneShot: true}, exists: true, wakeID: active.ID},
		{name: "notify action denied", watch: w.ExternalWatch{ID: active.ID, Status: w.ExternalWatchActive, OnMatch: w.ExternalWatchActionNotify}, exists: true, wakeID: active.ID},
		{name: "missing watch", watch: active, wakeID: active.ID},
		{name: "paused watch", watch: w.ExternalWatch{ID: active.ID, Status: w.ExternalWatchPaused, OnMatch: w.ExternalWatchActionWake}, exists: true, wakeID: active.ID},
		{name: "completed standing watch", watch: w.ExternalWatch{ID: active.ID, Status: w.ExternalWatchCompleted, OnMatch: w.ExternalWatchActionWake, LastTriggeredAt: now}, exists: true, wakeID: active.ID, triggeredAt: now},
		{name: "current completed one-shot", watch: completed, exists: true, wakeID: active.ID, triggeredAt: now, want: true},
		{name: "old completed one-shot", watch: completed, exists: true, wakeID: active.ID, triggeredAt: now.Add(-time.Microsecond)},
		{name: "next microsecond denied", watch: completed, exists: true, wakeID: active.ID, triggeredAt: now.Add(time.Microsecond)},
		{name: "zero trigger denied", watch: completed, exists: true, wakeID: active.ID},
		{name: "different watch", watch: active, exists: true, wakeID: "watch-2"},
		{name: "empty wake", watch: active, exists: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := OwnerSubscribed(tc.watch, tc.exists, tc.wakeID, tc.triggeredAt); got != tc.want {
				t.Fatalf("OwnerSubscribed() = %v, want %v", got, tc.want)
			}
		})
	}
}
