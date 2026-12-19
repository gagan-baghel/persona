package dispatchguard

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/codexwake"
)

func TestWakeRequiredOnlyForParkOrPausedGoal(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		waiting, known, paused bool
		want                   bool
	}{
		{"ordinary active send", false, false, false, false},
		{"missing goal metadata", false, false, false, false},
		{"structured wait", true, false, false, true},
		{"review already woke", false, true, false, true},
		{"node says paused", false, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := WakeRequired(tc.waiting, tc.known, tc.paused); got != tc.want {
				t.Fatalf("WakeRequired = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestWakeBookSerializesAgentsIndependently(t *testing.T) {
	var b WakeBook
	unlock := b.Lock(codexwake.Key{Machine: "box", Session: "s1"})
	other := make(chan struct{})
	go func() {
		b.Lock(codexwake.Key{Machine: "box", Session: "s2"})()
		close(other)
	}()
	select {
	case <-other:
	case <-time.After(time.Second):
		t.Fatal("another Agent was blocked")
	}
	unlock()
}
