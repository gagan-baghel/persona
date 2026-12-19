package cardpolicy

import (
	"testing"
	"time"
)

func TestAskCardHold(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	held := now.Add(-time.Minute)
	since := now.Add(-time.Minute)
	expires := now.Add(30 * time.Minute)
	const holdFor = 5 * time.Minute
	const busyMax = time.Hour

	tests := []struct {
		name           string
		held, since    time.Time
		expiresAt      time.Time
		chain          bool
		shown          bool
		busy           bool
		deliveryFailed bool
		want           int
	}{
		{name: "busy undelivered chain rung pauses the hold", chain: true, held: held, since: since, expiresAt: expires, busy: true, want: HoldPause},
		{name: "busy chain rung past the maximum runs its hold", chain: true, held: now.Add(-61 * time.Minute), since: now.Add(-6 * time.Minute), expiresAt: expires, busy: true, want: HoldMove},
		{name: "failed relay does not pause a busy chain rung", chain: true, held: held, since: since, expiresAt: expires, busy: true, deliveryFailed: true, want: HoldWait},
		{name: "failed relay moves after its hold", chain: true, held: held, since: now.Add(-6 * time.Minute), expiresAt: expires, busy: true, deliveryFailed: true, want: HoldMove},
		{name: "idle undelivered chain rung waits for its hold", chain: true, held: held, since: since, expiresAt: expires, want: HoldWait},
		{name: "idle undelivered chain rung moves after its hold", chain: true, held: held, since: now.Add(-6 * time.Minute), expiresAt: expires, want: HoldMove},
		{name: "delivered chain card follows its own hold while busy", chain: true, shown: true, held: held, since: since, expiresAt: expires, busy: true, want: HoldWait},
		{name: "delivered chain card moves after its hold", chain: true, shown: true, held: held, since: now.Add(-6 * time.Minute), expiresAt: expires, busy: true, want: HoldMove},
		{name: "near expiry moves a busy undelivered chain card now", chain: true, held: held, since: since, expiresAt: now.Add(90 * time.Second), busy: true, want: HoldMove},
		{name: "enough time before expiry keeps the busy pause", chain: true, held: held, since: since, expiresAt: now.Add(3 * time.Minute), busy: true, want: HoldPause},
		{name: "no expiry has no ttl move", chain: true, held: held, since: since, busy: true, want: HoldPause},
		{name: "ttl does not cut short a delivered chain card's hold", chain: true, shown: true, held: held, since: since, expiresAt: now.Add(time.Minute), busy: true, want: HoldWait},
		{name: "busy to-do rung not shown in turn pauses", held: held, since: since, expiresAt: expires, busy: true, want: HoldPause},
		{name: "shown to-do card does not pause for a busy rung", shown: true, held: held, since: since, expiresAt: expires, busy: true, want: HoldWait},
		{name: "to-do hold is not cut by chain ttl", held: held, since: since, expiresAt: now.Add(time.Minute), busy: true, want: HoldPause},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AskCardHold(now, tt.held, tt.since, tt.expiresAt, tt.chain, tt.shown, tt.busy, tt.deliveryFailed, holdFor, busyMax)
			if got != tt.want {
				t.Fatalf("AskCardHold() = %v, want %v", got, tt.want)
			}
		})
	}
}
